package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupCLIServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := &config.Config{
		Addr:         "127.0.0.1:5230",
		DataDir:      dataDir,
		MaxBlobMB:    10,
		ThumbCacheMB: 16,
	}
	_ = cfg.Finalize()

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blobSvc,
		NoteOps:     ops,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-test",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func runCLI(t *testing.T, ts *httptest.Server, stdin string, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(stdin),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: stdin == "",
		HTTPClient: ts.Client(),
	}
	fullArgs := append([]string{"--server", ts.URL}, args...)
	if err := runner.Run(context.Background(), fullArgs); err != nil {
		t.Fatalf("cli %v failed: %v (stderr: %s)", args, err, errOut.String())
	}
	return out.String()
}

func TestCLIEndToEndWorkflow(t *testing.T) {
	ts := setupCLIServer(t)

	// folder create & ls
	runCLI(t, ts, "", "folder", "create", "Work/Go", "--icon", "🐹")
	folderList := runCLI(t, ts, "", "folder", "ls")
	if !strings.Contains(folderList, "Work/Go") {
		t.Fatalf("expected Work/Go in folder ls: %s", folderList)
	}

	// add with inline #tag + --json
	addJSON := runCLI(t, ts, "", "add", "--title", "CLI Test", "--folder", "Work/Go", "--json", "Hello local server #cli")
	var created noteops.NoteDetail
	if err := json.Unmarshal([]byte(addJSON), &created); err != nil || created.ID == "" {
		t.Fatalf("decode add JSON: %v raw=%s", err, addJSON)
	}

	// append via stdin pipe
	runCLI(t, ts, "- Added from pipe", "append", created.ShortID)

	// show
	shown := runCLI(t, ts, "", "show", created.ShortID)
	if !strings.Contains(shown, "Added from pipe") || !strings.Contains(shown, "#cli") {
		t.Fatalf("unexpected show output:\n%s", shown)
	}

	// pin, tag, search, ls, mv, rm, restore
	runCLI(t, ts, "", "pin", created.ShortID)
	runCLI(t, ts, "", "tag", created.ShortID, "--add", "go,v2")
	searchOut := runCLI(t, ts, "", "search", "pipe", "--tag", "go")
	if !strings.Contains(searchOut, "CLI Test") {
		t.Fatalf("expected note in search: %s", searchOut)
	}
	runCLI(t, ts, "", "mv", created.ShortID, "--db")
	dbList := runCLI(t, ts, "", "ls", "--db")
	if !strings.Contains(dbList, "CLI Test") {
		t.Fatalf("expected note in ls --db: %s", dbList)
	}
	runCLI(t, ts, "", "rm", created.ShortID)
	runCLI(t, ts, "", "restore", created.ShortID)
	runCLI(t, ts, "", "unpin", created.ShortID)

	// export --out <zip>
	outZip := filepath.Join(t.TempDir(), "backup.zip")
	expJSON := runCLI(t, ts, "", "export", "--out", outZip, "--json")
	var exp cli.ExportResult
	if err := json.Unmarshal([]byte(expJSON), &exp); err != nil || exp.NoteCount != 1 {
		t.Fatalf("unexpected export result: %+v err=%v", exp, err)
	}
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	_ = zr.Close()

	// folder rm
	runCLI(t, ts, "", "folder", "rm", "Work/Go")
}

func TestCLITemplateCommands(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. template ls (human + --json + --scope)
	tplList := runCLI(t, ts, "", "template", "ls")
	if !strings.Contains(tplList, "会议纪要") || !strings.Contains(tplList, "读书笔记") || !strings.Contains(tplList, "技术方案") {
		t.Fatalf("expected 3 built-in templates in template ls:\n%s", tplList)
	}

	// Regression: each built-in template ID printed by `template ls` must be unique
	// and directly usable with `mote add --template <id>` without 409 ambiguous_id.
	lines := strings.Split(strings.TrimSpace(tplList), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines from template ls, got %d:\n%s", len(lines), tplList)
	}
	seenIDs := make(map[string]bool, len(lines))
	printedIDs := make([]string, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			t.Fatalf("empty template ls line: %q", line)
		}
		id := fields[0]
		if seenIDs[id] {
			t.Fatalf("duplicate template ID %q printed by template ls:\n%s", id, tplList)
		}
		seenIDs[id] = true
		printedIDs = append(printedIDs, id)
	}
	for _, id := range printedIDs {
		outJSON := runCLI(t, ts, "", "add", "--template", id, "--json")
		var created noteops.NoteDetail
		if err := json.Unmarshal([]byte(outJSON), &created); err != nil || created.ID == "" {
			t.Fatalf("add --template %s failed: err=%v raw=%s", id, err, outJSON)
		}
	}

	tplJSON := runCLI(t, ts, "", "template", "ls", "--scope", "note", "--json")
	var tplResp struct {
		Templates []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"templates"`
	}
	if err := json.Unmarshal([]byte(tplJSON), &tplResp); err != nil || len(tplResp.Templates) != 3 {
		t.Fatalf("decode template ls --json: err=%v raw=%s", err, tplJSON)
	}

	// 2. add --template into folder
	runCLI(t, ts, "", "folder", "create", "Team")
	addTplOut := runCLI(t, ts, "", "add", "--template", "会议纪要", "--folder", "Team", "--tag", "weekly", "--json")
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(addTplOut), &note1); err != nil || note1.ID == "" {
		t.Fatalf("decode add --template JSON: %v raw=%s", err, addTplOut)
	}
	if !strings.Contains(note1.Title, "会议纪要") || strings.Contains(note1.Title, "{{date}}") || note1.FolderPath != "Team" {
		t.Fatalf("unexpected template note1: %+v", note1)
	}

	// 3. add --template --db --title
	addDBOut := runCLI(t, ts, "", "add", "--template", "技术方案", "--db", "--title", "架构升级方案", "--json")
	var note2 noteops.NoteDetail
	if err := json.Unmarshal([]byte(addDBOut), &note2); err != nil || note2.ID == "" {
		t.Fatalf("decode add --template --db JSON: %v raw=%s", err, addDBOut)
	}
	if note2.Title != "架构升级方案" || note2.DatabaseID == nil || !strings.Contains(note2.Markdown, "```mermaid") {
		t.Fatalf("unexpected template db note2: %+v", note2)
	}
}

func TestCLIBacklinksAndWikilinks(t *testing.T) {
	ts := setupCLIServer(t)

	runCLI(t, ts, "", "folder", "create", "Work")
	targetJSON := runCLI(t, ts, "", "add", "--title", "架构文档", "--folder", "Work", "--json", "## 存储\n\n双池 SQLite。")
	var target noteops.NoteDetail
	if err := json.Unmarshal([]byte(targetJSON), &target); err != nil || target.ID == "" {
		t.Fatalf("decode target: %v raw=%s", err, targetJSON)
	}

	sourceJSON := runCLI(t, ts, "", "add", "--title", "迭代周报", "--json", "参考 [[Work/架构文档#存储]] 完成评审")
	var source noteops.NoteDetail
	if err := json.Unmarshal([]byte(sourceJSON), &source); err != nil || source.ID == "" {
		t.Fatalf("decode source: %v raw=%s", err, sourceJSON)
	}
	if len(source.Outlinks) != 1 || source.Outlinks[0].NoteID != target.ID || source.Outlinks[0].Heading != "存储" || !source.Outlinks[0].Exists {
		t.Fatalf("expected resolved outlink on CLI add, got %+v", source.Outlinks)
	}

	// mote backlinks <id-prefix> (human output)
	targetPrefix := target.ID[:18]
	sourcePrefix := source.ID[:18]
	blText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(blText, "Backlinks (1):") || !strings.Contains(blText, "迭代周报") || !strings.Contains(blText, "#存储") {
		t.Fatalf("unexpected backlinks CLI output:\n%s", blText)
	}

	// mote backlinks <id-prefix> --json
	blJSON := runCLI(t, ts, "", "backlinks", targetPrefix, "--json")
	var blRes noteops.NoteBacklinksResult
	if err := json.Unmarshal([]byte(blJSON), &blRes); err != nil {
		t.Fatalf("decode backlinks JSON: %v raw=%s", err, blJSON)
	}
	if len(blRes.Backlinks) != 1 || blRes.Backlinks[0].NoteID != source.ID {
		t.Fatalf("unexpected backlinks JSON result: %+v", blRes)
	}

	// mote show <id> prints concise Backlinks (1): section at the end
	showText := runCLI(t, ts, "", "show", targetPrefix)
	if !strings.Contains(showText, "Backlinks (1):") || !strings.Contains(showText, "迭代周报") {
		t.Fatalf("expected Backlinks section in mote show output:\n%s", showText)
	}

	// Soft-deleting source hides backlink; restoring brings it back
	runCLI(t, ts, "", "rm", sourcePrefix)
	emptyText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(emptyText, "(no backlinks)") {
		t.Fatalf("expected (no backlinks) after rm, got:\n%s", emptyText)
	}
	runCLI(t, ts, "", "restore", sourcePrefix)
	restoredText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(restoredText, "Backlinks (1):") {
		t.Fatalf("expected backlink restored after restore, got:\n%s", restoredText)
	}
}

func TestCLIImportMarkdownDirAndZip(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. Create a target folder and import a single .md file into it.
	runCLI(t, ts, "", "folder", "create", "Imported")
	tmpDir := t.TempDir()
	singleMD := filepath.Join(tmpDir, "Standalone.md")
	if err := os.WriteFile(singleMD, []byte("---\ntitle: Single Note\ntags: [cli]\n---\nHello single import"), 0o644); err != nil {
		t.Fatalf("write singleMD: %v", err)
	}

	singleJSON := runCLI(t, ts, "", "import", singleMD, "--folder", "Imported", "--json")
	var singleRes noteops.ImportResult
	if err := json.Unmarshal([]byte(singleJSON), &singleRes); err != nil {
		t.Fatalf("decode single import JSON: %v raw=%s", err, singleJSON)
	}
	if singleRes.NotesCreated != 1 || len(singleRes.NoteIDs) != 1 {
		t.Fatalf("unexpected single import result: %+v", singleRes)
	}

	// 2. Import an Obsidian-style local directory with nested .md, local .png, hidden .obsidian/, and wikilinks.
	vaultDir := filepath.Join(tmpDir, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Team"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 50, G: 100, B: 200, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	_ = os.WriteFile(filepath.Join(vaultDir, "assets", "cover.png"), pngBuf.Bytes(), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, ".obsidian", "skip.md"), []byte("ignored"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "Team", "Plan.md"), []byte("![Cover](../assets/cover.png)\n\n参见 [[Spec]]"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "Team", "Spec.md"), []byte("Spec details linking [[Single Note]]"), 0o644)

	dirJSON := runCLI(t, ts, "", "import", vaultDir, "--json")
	var dirRes noteops.ImportResult
	if err := json.Unmarshal([]byte(dirJSON), &dirRes); err != nil {
		t.Fatalf("decode dir import JSON: %v raw=%s", err, dirJSON)
	}
	if dirRes.FoldersCreated != 1 || dirRes.NotesCreated != 2 || dirRes.BlobsCreated != 1 || dirRes.LinksResolved != 2 {
		t.Fatalf("unexpected dir import result: %+v", dirRes)
	}

	// 3. Import a .zip file (human output)
	zipPath := filepath.Join(tmpDir, "archive.zip")
	var zBuf bytes.Buffer
	zw := zip.NewWriter(&zBuf)
	fw, _ := zw.Create("Notes/FromZip.md")
	_, _ = fw.Write([]byte("Zip note referencing [[Plan]]"))
	_ = zw.Close()
	if err := os.WriteFile(zipPath, zBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	zipText := runCLI(t, ts, "", "import", zipPath)
	if !strings.Contains(zipText, "Imported 1 notes") || !strings.Contains(zipText, "1 links resolved") {
		t.Fatalf("unexpected human import output: %q", zipText)
	}
}

func TestCLIBoardCommands(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. Empty board ls
	emptyOut := runCLI(t, ts, "", "board", "ls")
	if !strings.Contains(emptyOut, "(no whiteboards)") {
		t.Fatalf("expected (no whiteboards), got %q", emptyOut)
	}

	// 2. Create folder & whiteboard via `mote board new`
	runCLI(t, ts, "", "folder", "create", "Design")
	newJSON := runCLI(t, ts, "", "board", "new", "System Architecture", "--folder", "Design", "--json")
	var created struct {
		ID       string  `json:"id"`
		Title    string  `json:"title"`
		FolderID *string `json:"folder_id"`
	}
	if err := json.Unmarshal([]byte(newJSON), &created); err != nil || created.ID == "" {
		t.Fatalf("decode board new JSON: err=%v raw=%s", err, newJSON)
	}
	if created.Title != "System Architecture" || created.FolderID == nil {
		t.Fatalf("unexpected created board: %+v", created)
	}

	// 3. `mote board ls` human + --json
	lsText := runCLI(t, ts, "", "board", "ls")
	if !strings.Contains(lsText, "System Architecture") || !strings.Contains(lsText, "(0 elements)") {
		t.Fatalf("unexpected board ls text:\n%s", lsText)
	}
	lsJSON := runCLI(t, ts, "", "board", "ls", "--json")
	var lsPayload struct {
		Whiteboards []map[string]any `json:"whiteboards"`
	}
	if err := json.Unmarshal([]byte(lsJSON), &lsPayload); err != nil || len(lsPayload.Whiteboards) != 1 {
		t.Fatalf("decode board ls --json: err=%v raw=%s", err, lsJSON)
	}
	if _, hasScene := lsPayload.Whiteboards[0]["scene_json"]; hasScene {
		t.Fatal("board ls --json summaries should omit scene_json")
	}

	// 4. `mote board show <prefix>` human + --json
	prefix := created.ID[:16]
	showText := runCLI(t, ts, "", "board", "show", prefix)
	if !strings.Contains(showText, created.ID) || !strings.Contains(showText, "System Architecture") {
		t.Fatalf("unexpected board show text:\n%s", showText)
	}
	showJSON := runCLI(t, ts, "", "board", "show", prefix, "--json")
	var shown map[string]any
	if err := json.Unmarshal([]byte(showJSON), &shown); err != nil {
		t.Fatalf("decode board show --json: %v", err)
	}
	if _, hasScene := shown["scene_json"]; !hasScene {
		t.Fatalf("expected scene_json in board show --json: %s", showJSON)
	}

	// 5. Soft delete, restore, then permanent delete
	rmOut := runCLI(t, ts, "", "board", "rm", prefix)
	if !strings.Contains(rmOut, "Deleted whiteboard") {
		t.Fatalf("unexpected board rm output: %q", rmOut)
	}
	if afterSoft := runCLI(t, ts, "", "board", "ls"); !strings.Contains(afterSoft, "(no whiteboards)") {
		t.Fatalf("expected board hidden after soft rm, got:\n%s", afterSoft)
	}
	restoreOut := runCLI(t, ts, "", "board", "restore", prefix)
	if !strings.Contains(restoreOut, "Restored whiteboard") {
		t.Fatalf("unexpected board restore output: %q", restoreOut)
	}
	permOut := runCLI(t, ts, "", "board", "rm", prefix, "--permanent")
	if !strings.Contains(permOut, "Permanently deleted whiteboard") {
		t.Fatalf("unexpected board rm --permanent output: %q", permOut)
	}
}
