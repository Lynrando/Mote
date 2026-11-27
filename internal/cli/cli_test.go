package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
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
