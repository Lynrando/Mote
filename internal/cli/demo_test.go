package cli_test

import (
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

func runDemoCLI(t *testing.T, extraFlags []string, args ...string) string {
	t.Helper()
	var out, errBuf bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errBuf,
		StdinIsTTY: true,
	}
	full := append([]string{}, extraFlags...)
	full = append(full, args...)
	if err := runner.Run(context.Background(), full); err != nil {
		t.Fatalf("mote %v failed: %v (stderr=%s)", full, err, errBuf.String())
	}
	return out.String()
}

func TestCLIDemoAndSeedDirectAndHTTP(t *testing.T) {
	// --- 1. Direct SQLite WAL mode (--direct --data <dir>) ---
	dataDir := t.TempDir()
	directFlags := []string{"--direct", "--data", dataDir}

	// Pre-create a user note and ensure `mote demo` preserves it.
	userJSON := runDemoCLI(t, directFlags, "add", "Keep my note safe.", "--title", "User Note", "--json")
	var userNote noteops.NoteDetail
	if err := json.Unmarshal([]byte(userJSON), &userNote); err != nil {
		t.Fatalf("unmarshal user note: %v", err)
	}

	rawSeed := runDemoCLI(t, directFlags, "demo", "--json")
	var res1 noteops.SeedDemoResult
	if err := json.Unmarshal([]byte(rawSeed), &res1); err != nil {
		t.Fatalf("unmarshal demo result: %v (raw=%s)", err, rawSeed)
	}
	if res1.AlreadySeeded || res1.NotesCreated != 4 || res1.RecordsCreated != 6 || res1.ViewsCreated != 4 {
		t.Fatalf("unexpected direct seed result: %+v", res1)
	}

	// Alias `mote seed` on an already-seeded workspace reports up-to-date idempotently.
	secondText := runDemoCLI(t, directFlags, "seed")
	if !strings.Contains(secondText, "already up to date") {
		t.Fatalf("expected idempotent 'already up to date' output from mote seed, got %q", secondText)
	}

	// Verify user note is still present via CLI show.
	checkUser := runDemoCLI(t, directFlags, "show", userNote.ID[:18], "--json")
	if !strings.Contains(checkUser, "Keep my note safe.") {
		t.Fatalf("expected user note preserved after mote demo, got %s", checkUser)
	}

	// --- 2. Live HTTP server mode (mote --server <url> demo) ---
	ctx := context.Background()
	srvDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = srvDir
	_ = cfg.Finalize()

	store, err := sqlite.Open(ctx, filepath.Join(srvDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	localStore, err := local.New(srvDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	srv := server.New(server.Dependencies{
		Config:          cfg,
		Store:           store,
		Broker:          broker,
		BlobService:     blobSvc,
		NoteOps:         ops,
		DesktopSettings: config.NewDesktopSettingsStore(cfg),
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:         "test",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	httpFlags := []string{"--server", ts.URL}
	httpText := runDemoCLI(t, httpFlags, "demo")
	if !strings.Contains(httpText, "Seeded Mote demo workspace: 4 notes, 6 roadmap records (4 views)") {
		t.Fatalf("unexpected HTTP mote demo output: %q", httpText)
	}

	resetJSON := runDemoCLI(t, httpFlags, "demo", "--reset", "--json")
	var resReset noteops.SeedDemoResult
	if err := json.Unmarshal([]byte(resetJSON), &resReset); err != nil {
		t.Fatalf("unmarshal HTTP demo --reset JSON: %v", err)
	}
	if resReset.AlreadySeeded || resReset.NotesCreated != 4 {
		t.Fatalf("unexpected HTTP demo --reset result: %+v", resReset)
	}
}
