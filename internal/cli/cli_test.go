package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/service/noteops"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type cliTestEnv struct {
	srv     *server.Server
	httpCli *http.Client
	blobSvc *blob.Service
	crdtSvc *crdt.Service
}

func setupCLITestEnv(t *testing.T) *cliTestEnv {
	t.Helper()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.Addr = "127.0.0.1:5230"
	cfg.DataDir = dataDir
	cfg.DB.DSN = filepath.Join(dataDir, "cli.db")
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}

	store, err := sqlite.Open(context.Background(), cfg.DB.DSN)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	loc, err := local.New("local", dataDir, false)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	reg := storage.NewRegistry()
	_ = reg.Register(loc, false)
	_ = reg.SetDefault("local")

	h := hub.New()
	sSvc := syncsvc.NewService(store, h, cfg.GCGraceDays)
	cSvc := crdt.NewService(store, h, cfg.GCGraceDays)
	bSvc := blob.NewService(store, reg, cfg.MaxBlobBytes(), cfg.GCGraceDays, cfg.ThumbCacheDir(), cfg.ThumbCacheMB)

	srv := server.New(server.Dependencies{
		Config:        cfg,
		Store:         store,
		Registry:      reg,
		Hub:           h,
		SyncService:   sSvc,
		CRDTService:   cSvc,
		BlobService:   bSvc,
		Authenticator: server.NoopAuthenticator{},
		Version:       "0.1.0-test",
	})

	// Route all CLI HTTP calls directly into srv.Handler() with zero TCP port binding.
	handler := srv.Handler()
	httpCli := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec.Result(), nil
		}),
	}
	return &cliTestEnv{
		srv:     srv,
		httpCli: httpCli,
		blobSvc: bSvc,
		crdtSvc: cSvc,
	}
}

func (e *cliTestEnv) runCLI(t *testing.T, stdin string, isTTY bool, args ...string) (string, string, error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(stdin),
		Out:        &outBuf,
		ErrOut:     &errBuf,
		StdinIsTTY: isTTY,
		HTTPClient: e.httpCli,
		DeviceID:   "cli-test-device",
	}
	err := runner.Run(context.Background(), args)
	return outBuf.String(), errBuf.String(), err
}

func TestCLIAllSubcommandsAndExportZip(t *testing.T) {
	env := setupCLITestEnv(t)

	// 1. folder create (root + nested via --parent) + folder ls
	out, _, err := env.runCLI(t, "", true, "folder", "create", "Work", "--icon", "💼")
	if err != nil || !strings.Contains(out, "Work") {
		t.Fatalf("folder create Work failed: err=%v out=%q", err, out)
	}
	out, _, err = env.runCLI(t, "", true, "folder", "create", "Backend", "--parent", "Work", "--json")
	if err != nil {
		t.Fatalf("folder create Backend failed: %v", err)
	}
	var subFolder noteops.FolderInfo
	if err := json.Unmarshal([]byte(out), &subFolder); err != nil || subFolder.Path != "Work/Backend" {
		t.Fatalf("unexpected subfolder JSON: %v %s", err, out)
	}
	out, _, err = env.runCLI(t, "", true, "folder", "ls")
	if err != nil || !strings.Contains(out, "Work/Backend") {
		t.Fatalf("folder ls failed: err=%v out=%q", err, out)
	}

	// 2. add with positional args, inline #tag, explicit --tag, --folder, --pin, --json
	out, _, err = env.runCLI(t, "", true,
		"add", "Build #MCP server & CLI",
		"--title", "Roadmap",
		"--folder", "Work/Backend",
		"--tag", "go,release",
		"--pin",
		"--json",
	)
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(out), &note1); err != nil {
		t.Fatalf("unmarshal add JSON: %v (%s)", err, out)
	}
	if note1.Title != "Roadmap" || note1.FolderPath != "Work/Backend" || !note1.Pinned || len(note1.Tags) != 3 {
		t.Fatalf("unexpected note1: %+v", note1)
	}

	// 3. add via stdin pipe (to Inbox)
	out, _, err = env.runCLI(t, "Piped memo from stdin #quick", false, "add", "--json")
	if err != nil {
		t.Fatalf("add via stdin failed: %v", err)
	}
	var noteInbox noteops.NoteDetail
	_ = json.Unmarshal([]byte(out), &noteInbox)
	if !strings.Contains(noteInbox.PlainText, "Piped memo from stdin") {
		t.Fatalf("unexpected stdin note: %+v", noteInbox)
	}

	// 4. add via --file into --db
	tmpFile := filepath.Join(t.TempDir(), "draft.md")
	_ = os.WriteFile(tmpFile, []byte("# DB Item\n- Task one"), 0o600)
	out, _, err = env.runCLI(t, "", true, "add", "--file", tmpFile, "--title", "DB Spec", "--db", "--json")
	if err != nil {
		t.Fatalf("add --file --db failed: %v", err)
	}
	var noteDB noteops.NoteDetail
	_ = json.Unmarshal([]byte(out), &noteDB)
	if noteDB.DatabaseID == nil || *noteDB.DatabaseID != model.SysDefaultDatabaseID {
		t.Fatalf("expected noteDB in default database: %+v", noteDB)
	}

	// 5. append via positional args AND stdin pipe
	if _, _, err := env.runCLI(t, "", true, "append", note1.ShortID, "Appended from args"); err != nil {
		t.Fatalf("append args failed: %v", err)
	}
	if _, _, err := env.runCLI(t, "Appended from stdin", false, "append", note1.ShortID); err != nil {
		t.Fatalf("append stdin failed: %v", err)
	}

	// 6. show (human + json)
	out, _, err = env.runCLI(t, "", true, "show", note1.ShortID)
	if err != nil || !strings.Contains(out, "Appended from args") || !strings.Contains(out, "Appended from stdin") {
		t.Fatalf("show failed: err=%v out=%q", err, out)
	}

	// 7. ls (inbox, folder, tag, pinned, db)
	out, _, err = env.runCLI(t, "", true, "ls", "--inbox")
	if err != nil || !strings.Contains(out, noteInbox.ShortID) {
		t.Fatalf("ls --inbox failed: err=%v out=%q", err, out)
	}
	out, _, err = env.runCLI(t, "", true, "ls", "--folder", "Work", "--tag", "mcp")
	if err != nil || !strings.Contains(out, note1.ShortID) {
		t.Fatalf("ls --folder Work --tag mcp failed: err=%v out=%q", err, out)
	}
	out, _, err = env.runCLI(t, "", true, "ls", "--db")
	if err != nil || !strings.Contains(out, noteDB.ShortID) {
		t.Fatalf("ls --db failed: err=%v out=%q", err, out)
	}
	out, _, err = env.runCLI(t, "", true, "ls", "--pinned")
	if err != nil || !strings.Contains(out, note1.ShortID) {
		t.Fatalf("ls --pinned failed: err=%v out=%q", err, out)
	}

	// 8. search
	out, _, err = env.runCLI(t, "", true, "search", "Appended", "--folder", "Work", "--limit", "5")
	if err != nil || !strings.Contains(out, note1.ShortID) {
		t.Fatalf("search failed: err=%v out=%q", err, out)
	}

	// 9. tag --add / --rm
	out, _, err = env.runCLI(t, "", true, "tag", note1.ShortID, "--add", "v1,urgent", "--rm", "release", "--json")
	if err != nil {
		t.Fatalf("tag failed: %v", err)
	}
	var tagged noteops.NoteDetail
	_ = json.Unmarshal([]byte(out), &tagged)
	tagsLower := strings.ToLower(strings.Join(tagged.Tags, ","))
	if !strings.Contains(tagsLower, "urgent") || strings.Contains(tagsLower, "release") {
		t.Fatalf("unexpected tags after tag command: %v", tagged.Tags)
	}

	// 10. unpin / pin
	if _, _, err := env.runCLI(t, "", true, "unpin", note1.ShortID); err != nil {
		t.Fatalf("unpin failed: %v", err)
	}
	if _, _, err := env.runCLI(t, "", true, "pin", note1.ShortID); err != nil {
		t.Fatalf("pin failed: %v", err)
	}

	// 11. mv (--inbox -> --folder)
	if _, _, err := env.runCLI(t, "", true, "mv", noteInbox.ShortID, "--folder", "Work"); err != nil {
		t.Fatalf("mv --folder failed: %v", err)
	}
	if _, _, err := env.runCLI(t, "", true, "mv", noteInbox.ShortID, "--inbox"); err != nil {
		t.Fatalf("mv --inbox failed: %v", err)
	}

	// 12. rm -> ls --trash -> restore
	if _, _, err := env.runCLI(t, "", true, "rm", noteInbox.ShortID); err != nil {
		t.Fatalf("rm failed: %v", err)
	}
	out, _, err = env.runCLI(t, "", true, "ls", "--trash")
	if err != nil || !strings.Contains(out, noteInbox.ShortID) {
		t.Fatalf("ls --trash failed: err=%v out=%q", err, out)
	}
	if _, _, err := env.runCLI(t, "", true, "restore", noteInbox.ShortID); err != nil {
		t.Fatalf("restore failed: %v", err)
	}

	// 13. Upload a real PNG blob and attach it as cover_blob_hash on note1 so `mote export` downloads it!
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()
	sum := sha256.Sum256(pngBytes)
	blobSHA := hex.EncodeToString(sum[:])
	if _, err := env.blobSvc.PutStream(context.Background(), blobSHA, "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)), nil, nil); err != nil {
		t.Fatalf("PutStream blob: %v", err)
	}
	// Reference blob via CRDT projection so cover_blob_hash is populated on note1.
	state, err := env.crdtSvc.GetState(context.Background(), note1.ID, 0)
	if err != nil || len(state.Updates) == 0 {
		t.Fatalf("GetState: %v", err)
	}
	if _, err := env.crdtSvc.AppendUpdate(context.Background(), note1.ID, "cli-test-device", crdt.AppendUpdateRequest{
		OpID:      model.NewUUIDv7(),
		UpdateB64: base64.StdEncoding.EncodeToString([]byte{0, 0}), // empty valid Yjs update carrying cover projection
		Projection: &crdt.ProjectionInput{
			Title:         note1.Title,
			PlainText:     "Build #MCP server & CLI\nAppended from args\nAppended from stdin",
			Excerpt:       "Build #MCP server & CLI Appended from args Appended from stdin",
			CoverBlobHash: blobSHA,
			BlobHashes:    []string{blobSHA},
			HLC:           model.MaxHLCPlusOne(9999999999999, "cli-test"),
		},
	}); err != nil {
		t.Fatalf("attach cover blob projection: %v", err)
	}

	// 14. export --out <backup.zip>
	zipPath := filepath.Join(t.TempDir(), "backup.zip")
	out, _, err = env.runCLI(t, "", true, "export", "--out", zipPath, "--json")
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	var expRes cli.ExportResult
	if err := json.Unmarshal([]byte(out), &expRes); err != nil {
		t.Fatalf("unmarshal export JSON: %v (%s)", err, out)
	}
	if expRes.NoteCount != 3 || expRes.BlobCount != 1 {
		t.Fatalf("expected 3 notes and 1 blob in export, got %+v", expRes)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer zr.Close()

	zipContents := make(map[string]string)
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", zf.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		zipContents[zf.Name] = string(b)
	}

	roadmapMD, ok := zipContents["Work/Backend/Roadmap.md"]
	if !ok {
		t.Fatalf("missing Work/Backend/Roadmap.md in zip; entries=%v", expRes.Files)
	}
	if !strings.Contains(roadmapMD, "---\nid:") || !strings.Contains(roadmapMD, "Appended from stdin") {
		t.Fatalf("unexpected Roadmap.md content:\n%s", roadmapMD)
	}
	if _, ok := zipContents["Database/DB Spec.md"]; !ok {
		t.Fatalf("missing Database/DB Spec.md in zip; entries=%v", expRes.Files)
	}
	assetEntry := "assets/" + blobSHA + ".png"
	if gotBlob, ok := zipContents[assetEntry]; !ok || gotBlob != string(pngBytes) {
		t.Fatalf("missing or corrupted %s in zip; entries=%v", assetEntry, expRes.Files)
	}

	// 15. folder rm (non-cascading)
	if _, _, err := env.runCLI(t, "", true, "folder", "rm", "Work/Backend"); err != nil {
		t.Fatalf("folder rm failed: %v", err)
	}

	// 16. mote mcp stdio subcommand via Runner
	mcpInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_tags","arguments":{}}}`,
		"",
	}, "\n")
	out, errStr, err := env.runCLI(t, mcpInput, false, "--server", "http://127.0.0.1:5230", "mcp")
	if err != nil {
		t.Fatalf("mote mcp failed: %v (stderr=%s)", err, errStr)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], "urgent") {
		t.Fatalf("unexpected mote mcp stdio output:\n%s", out)
	}
}

func TestLoadOrCreateDeviceIDPersists(t *testing.T) {
	tmpCfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmpCfg)

	id1 := cli.LoadOrCreateDeviceID()
	id2 := cli.LoadOrCreateDeviceID()
	if id1 == "" || id1 != id2 {
		t.Fatalf("expected stable persisted device_id, got %q then %q", id1, id2)
	}
	if _, err := os.Stat(filepath.Join(tmpCfg, "mote", "device_id")); err != nil {
		t.Fatalf("expected device_id file persisted under XDG_CONFIG_HOME: %v", err)
	}
}
