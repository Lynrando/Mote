package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

func runDirectCLIJSON(t *testing.T, dataDir string, args ...string) string {
	t.Helper()
	var out, errBuf bytes.Buffer
	runner := &Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errBuf,
		StdinIsTTY: true,
	}
	full := append([]string{"--direct", "--data", dataDir, "--json"}, args...)
	if err := runner.Run(context.Background(), full); err != nil {
		t.Fatalf("cli %v failed: %v (stderr=%s)", full, err, errBuf.String())
	}
	return out.String()
}

func TestCLISyncTwoDevicesOfflineOutboxFlushAndRoundTrip(t *testing.T) {
	t.Setenv(config.EnvSyncDir, "")
	t.Setenv(config.EnvSyncPassphrase, "")
	dirA := filepath.Join(t.TempDir(), "dev-a-local")
	dirB := filepath.Join(t.TempDir(), "dev-b-local")
	syncDir := filepath.Join(t.TempDir(), "shared-cloud-sync")
	passphrase := "cli-e2ee-passphrase-2026"

	// 1. Device A creates a note before configuring sync, then runs `mote sync set <syncDir> --passphrase ...`.
	t.Setenv(config.EnvDeviceID, "cli_dev_a")
	rawNote1 := runDirectCLIJSON(t, dirA, "add", "--title", "First Note", "--tag", "sync", "Initial body from A.")
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(rawNote1), &note1); err != nil {
		t.Fatalf("decode note1: %v", err)
	}

	rawSetA := runDirectCLIJSON(t, dirA, "sync", "set", syncDir, "--passphrase", passphrase)
	var setResA SyncActionResult
	if err := json.Unmarshal([]byte(rawSetA), &setResA); err != nil {
		t.Fatalf("decode sync set A: %v", err)
	}
	if !setResA.Status.Enabled || !setResA.Status.Encrypted || setResA.Status.Locked || !config.SameDataDirPath(setResA.Status.SyncDir, syncDir) {
		t.Fatalf("unexpected sync status A: %+v", setResA.Status)
	}
	if !strings.HasPrefix(setResA.RecoveryKey, "MOTE-") {
		t.Fatalf("expected recovery key returned on initial encrypted setup, got %q", setResA.RecoveryKey)
	}
	if setResA.Report == nil || setResA.Report.PushedOps == 0 {
		t.Fatalf("expected baseline pushed ops on Device A, got %+v", setResA.Report)
	}
	for _, forbidden := range []string{"mote.db", "mote.db-wal", "mote.db-shm"} {
		if _, err := os.Stat(filepath.Join(syncDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("sync folder MUST NEVER contain %s", forbidden)
		}
	}

	// 2. Device A adds a second note offline WITHOUT passing any passphrase — cached local VEK auto-encrypts & flushes on CLI exit!
	_ = runDirectCLIJSON(t, dirA, "add", "--title", "Auto Flushed Offline Note", "Flushed on CLI exit.")

	// 3. Device B connects to the same encrypted Sync Folder with passphrase -> receives BOTH notes as local plaintext!
	t.Setenv(config.EnvDeviceID, "cli_dev_b")
	rawSetB := runDirectCLIJSON(t, dirB, "sync", "set", syncDir, "--passphrase", passphrase)
	var setResB SyncActionResult
	if err := json.Unmarshal([]byte(rawSetB), &setResB); err != nil {
		t.Fatalf("decode sync set B: %v", err)
	}
	if setResB.Report == nil || setResB.Report.PulledOps == 0 {
		t.Fatalf("expected Device B to pull ops from Device A, got %+v", setResB.Report)
	}

	rawListB := runDirectCLIJSON(t, dirB, "ls", "--limit", "20")
	var listB noteops.NoteListResult
	if err := json.Unmarshal([]byte(rawListB), &listB); err != nil {
		t.Fatalf("decode ls B: %v", err)
	}
	titlesB := make(map[string]bool)
	for _, item := range listB.Notes {
		titlesB[item.Title] = true
	}
	if !titlesB["First Note"] || !titlesB["Auto Flushed Offline Note"] {
		t.Fatalf("Device B missing synced notes from Device A: got %+v", titlesB)
	}

	// 4. Device B appends to note1 (auto-flushes encrypted on exit) -> Device A runs `mote sync` -> sees B's edit in plaintext!
	_ = runDirectCLIJSON(t, dirB, "append", note1.ID, "Appended from Device B.")

	t.Setenv(config.EnvDeviceID, "cli_dev_a")
	rawSyncA := runDirectCLIJSON(t, dirA, "sync")
	var syncResA SyncActionResult
	if err := json.Unmarshal([]byte(rawSyncA), &syncResA); err != nil {
		t.Fatalf("decode sync A: %v", err)
	}
	if syncResA.Report == nil || syncResA.Report.PulledOps == 0 {
		t.Fatalf("expected Device A to pull Device B's append, got %+v", syncResA.Report)
	}

	rawShowA := runDirectCLIJSON(t, dirA, "show", note1.ID)
	var shownA noteops.NoteDetail
	if err := json.Unmarshal([]byte(rawShowA), &shownA); err != nil {
		t.Fatalf("decode show A: %v", err)
	}
	if !strings.Contains(shownA.Markdown, "Appended from Device B.") {
		t.Fatalf("expected Device A note body to include Device B append, got %q", shownA.Markdown)
	}

	// 5. Device A locks sync (`mote sync lock`) -> local `mote show` still sees plaintext, then unlocks via recovery key and rotates passphrase!
	rawLockA := runDirectCLIJSON(t, dirA, "sync", "lock")
	var lockResA SyncActionResult
	if err := json.Unmarshal([]byte(rawLockA), &lockResA); err != nil {
		t.Fatalf("decode lock A: %v", err)
	}
	if !lockResA.Status.Locked || lockResA.Status.State != syncfolder.StateLocked {
		t.Fatalf("expected locked state on A, got %+v", lockResA.Status)
	}
	rawShowLocked := runDirectCLIJSON(t, dirA, "show", note1.ID)
	if !strings.Contains(rawShowLocked, "Appended from Device B.") {
		t.Fatalf("CLI show must still read local plaintext while sync is locked, got %q", rawShowLocked)
	}
	rawUnlockA := runDirectCLIJSON(t, dirA, "sync", "unlock", "--recovery-key", setResA.RecoveryKey)
	var unlockResA SyncActionResult
	if err := json.Unmarshal([]byte(rawUnlockA), &unlockResA); err != nil {
		t.Fatalf("decode unlock A: %v", err)
	}
	if unlockResA.Status.Locked {
		t.Fatalf("expected unlocked status on A, got %+v", unlockResA.Status)
	}
	rawPasswdA := runDirectCLIJSON(t, dirA, "sync", "passwd", "--passphrase", "cli-new-passphrase-2026", "--rotate-recovery")
	var passwdResA SyncActionResult
	if err := json.Unmarshal([]byte(rawPasswdA), &passwdResA); err != nil {
		t.Fatalf("decode passwd A: %v", err)
	}
	if passwdResA.RecoveryKey == "" || passwdResA.RecoveryKey == setResA.RecoveryKey {
		t.Fatalf("expected rotated recovery key from sync passwd, got %q", passwdResA.RecoveryKey)
	}

	// `mote sync passwd` without --passphrase MUST fail even if MOTE_SYNC_PASSPHRASE is set in env!
	t.Setenv(config.EnvSyncPassphrase, "old-env-secret-must-not-be-reused")
	{
		var o, e bytes.Buffer
		r := &Runner{In: strings.NewReader(""), Out: &o, ErrOut: &e, StdinIsTTY: true}
		if err := r.Run(context.Background(), []string{"--direct", "--data", dirA, "sync", "passwd"}); err == nil {
			t.Fatal("expected `mote sync passwd` without --passphrase to fail instead of reusing MOTE_SYNC_PASSPHRASE")
		}
		// Passing both --passphrase and --recovery-key must be rejected cleanly.
		if err := r.Run(context.Background(), []string{"--direct", "--data", dirA, "sync", "unlock", "--passphrase", "a", "--recovery-key", "b"}); err == nil {
			t.Fatal("expected error when both --passphrase and --recovery-key are provided")
		}
	}
	t.Setenv(config.EnvSyncPassphrase, "")

	// 6. Device B disables sync (`mote sync off`), verifies `sync status --json` and error on `mote sync`.
	t.Setenv(config.EnvDeviceID, "cli_dev_b")
	rawOffB := runDirectCLIJSON(t, dirB, "sync", "off")
	var offResB SyncActionResult
	if err := json.Unmarshal([]byte(rawOffB), &offResB); err != nil {
		t.Fatalf("decode sync off B: %v", err)
	}
	if offResB.Status.Enabled || offResB.Status.State != syncfolder.StateDisabled {
		t.Fatalf("expected sync disabled after off, got %+v", offResB.Status)
	}

	rawStatusB := runDirectCLIJSON(t, dirB, "sync", "status")
	var stB syncfolder.SyncStatus
	if err := json.Unmarshal([]byte(rawStatusB), &stB); err != nil {
		t.Fatalf("decode sync status B: %v", err)
	}
	if stB.Enabled {
		t.Fatalf("expected sync status Enabled=false after off, got %+v", stB)
	}

	var outErr, errBuf bytes.Buffer
	runner := &Runner{In: strings.NewReader(""), Out: &outErr, ErrOut: &errBuf, StdinIsTTY: true}
	if err := runner.Run(context.Background(), []string{"--direct", "--data", dirB, "sync"}); err == nil {
		t.Fatal("expected error running `mote sync` when sync folder is disabled")
	}
}

func TestSyncGCCLIDirectAndHTTPServerModes(t *testing.T) {
	t.Setenv(config.EnvSyncDir, "")
	t.Setenv(config.EnvSyncPassphrase, "")
	t.Setenv(config.EnvDeviceID, "cli_gc_dev")

	passphrase := "cli-gc-passphrase-2026"

	// Part 1: Direct offline mode (`--direct`).
	t.Run("DirectOfflineMode", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "direct-local")
		syncDir := filepath.Join(t.TempDir(), "direct-cloud-sync")

		_ = runDirectCLIJSON(t, dataDir, "add", "--title", "Direct GC Note 1", "Body 1")
		_ = runDirectCLIJSON(t, dataDir, "sync", "set", syncDir, "--passphrase", passphrase)
		_ = runDirectCLIJSON(t, dataDir, "add", "--title", "Direct GC Note 2", "Body 2")

		orphanPath := filepath.Join(syncDir, "blobs", "12", "34", strings.Repeat("1", 64)+syncfolder.BlobFileExt)
		if err := os.MkdirAll(filepath.Dir(orphanPath), 0o755); err != nil {
			t.Fatalf("MkdirAll orphan: %v", err)
		}
		if err := os.WriteFile(orphanPath, bytes.Repeat([]byte("D"), 150), 0o644); err != nil {
			t.Fatalf("WriteFile orphan: %v", err)
		}

		// Lock -> `mote sync gc` must fail cleanly.
		_ = runDirectCLIJSON(t, dataDir, "sync", "lock")
		{
			var out, errBuf bytes.Buffer
			r := &Runner{In: strings.NewReader(""), Out: &out, ErrOut: &errBuf, StdinIsTTY: true}
			if err := r.Run(context.Background(), []string{"--direct", "--data", dataDir, "sync", "gc", "--json"}); err == nil {
				t.Fatal("expected `mote sync gc` while locked to fail")
			}
		}
		_ = runDirectCLIJSON(t, dataDir, "sync", "unlock", "--passphrase", passphrase)

		// Dry-run via CLI JSON.
		rawDry := runDirectCLIJSON(t, dataDir, "sync", "gc", "--dry-run", "--keep-snapshots", "2")
		var dryRep syncfolder.GCReport
		if err := json.Unmarshal([]byte(rawDry), &dryRep); err != nil {
			t.Fatalf("decode dry GCReport: %v", err)
		}
		if !dryRep.DryRun || dryRep.DeletedBlobs != 1 || dryRep.ReclaimedBytes != 150 {
			t.Fatalf("unexpected direct dry-run GCReport: %+v", dryRep)
		}
		if _, err := os.Stat(orphanPath); err != nil {
			t.Fatalf("expected orphan blob preserved after dry-run: %v", err)
		}

		// Real GC via CLI JSON compacts snapshot and prunes chunks + orphan blob.
		rawReal := runDirectCLIJSON(t, dataDir, "sync", "gc", "--keep-snapshots", "2")
		var realRep syncfolder.GCReport
		if err := json.Unmarshal([]byte(rawReal), &realRep); err != nil {
			t.Fatalf("decode real GCReport: %v", err)
		}
		if realRep.DryRun || !realRep.SnapshotCompacted || realRep.RetainedSnapshots != 1 ||
			realRep.DeletedChunks < 2 || realRep.DeletedBlobs != 1 || realRep.ReclaimedBytes <= 150 {
			t.Fatalf("unexpected direct real GCReport: %+v", realRep)
		}
		if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
			t.Fatal("expected orphan blob deleted after real CLI GC")
		}

		// Also verify human-readable non-JSON output works cleanly.
		var humanOut, humanErr bytes.Buffer
		r := &Runner{In: strings.NewReader(""), Out: &humanOut, ErrOut: &humanErr, StdinIsTTY: true}
		if err := r.Run(context.Background(), []string{"--direct", "--data", dataDir, "sync", "gc", "--dry-run"}); err != nil {
			t.Fatalf("human-readable sync gc --dry-run failed: %v", err)
		}
		if !strings.Contains(humanOut.String(), "Sync GC (dry-run)") {
			t.Fatalf("unexpected human-readable output: %q", humanOut.String())
		}
	})

	// Part 2: HTTP Server mode (`--server <url>`).
	t.Run("HTTPServerMode", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		dataDir := filepath.Join(t.TempDir(), "http-local")
		syncDir := filepath.Join(t.TempDir(), "http-cloud-sync")

		cfg := config.Defaults()
		cfg.DataDir = dataDir
		if err := cfg.Finalize(); err != nil {
			t.Fatalf("Finalize: %v", err)
		}
		store, err := sqlite.Open(ctx, cfg.DBPath())
		if err != nil {
			t.Fatalf("sqlite.Open: %v", err)
		}
		defer store.Close()

		localStore, err := local.New(cfg.DataDir)
		if err != nil {
			t.Fatalf("local.New: %v", err)
		}
		broker := events.NewBroker()
		blobSvc := blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
		ops := noteops.NewService(store, broker)
		syncMgr, err := syncfolder.New(syncfolder.Options{
			Store:             store,
			DataDir:           cfg.DataDir,
			DeviceID:          "cli_http_gc_dev",
			KDFParams:         &syncfolder.Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
			SnapshotThreshold: 500,
		})
		if err != nil {
			t.Fatalf("syncfolder.New: %v", err)
		}
		defer syncMgr.Close()

		srv := server.New(server.Dependencies{
			Config:      cfg,
			Store:       store,
			Broker:      broker,
			BlobService: blobSvc,
			NoteOps:     ops,
			SyncManager: syncMgr,
			Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
			Version:     "test-http",
		})

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		baseURL := "http://" + ln.Addr().String()
		srvDone := make(chan error, 1)
		go func() {
			srvDone <- srv.ServeListener(ctx, ln)
		}()
		t.Cleanup(func() {
			cancel()
			<-srvDone
		})
		<-srv.ServerInfoReady()

		runHTTPCLI := func(args ...string) string {
			t.Helper()
			var out, errBuf bytes.Buffer
			r := &Runner{In: strings.NewReader(""), Out: &out, ErrOut: &errBuf, StdinIsTTY: true}
			full := append([]string{"--server", baseURL}, args...)
			if err := r.Run(ctx, full); err != nil {
				t.Fatalf("http cli %v failed: %v (stderr=%s)", full, err, errBuf.String())
			}
			return out.String()
		}

		_ = runHTTPCLI("add", "--title", "HTTP GC Note 1", "Alpha", "--json")
		_ = runHTTPCLI("sync", "set", syncDir, "--passphrase", passphrase, "--json")
		_ = runHTTPCLI("add", "--title", "HTTP GC Note 2", "Beta", "--json")
		_ = runHTTPCLI("sync", "now", "--json")

		orphanPath := filepath.Join(syncDir, "blobs", "98", "76", strings.Repeat("9", 64)+syncfolder.BlobFileExt)
		if err := os.MkdirAll(filepath.Dir(orphanPath), 0o755); err != nil {
			t.Fatalf("MkdirAll orphan: %v", err)
		}
		if err := os.WriteFile(orphanPath, bytes.Repeat([]byte("H"), 320), 0o644); err != nil {
			t.Fatalf("WriteFile orphan: %v", err)
		}

		rawDry := runHTTPCLI("sync", "gc", "--dry-run", "--keep-snapshots", "1", "--json")
		var dryRep syncfolder.GCReport
		if err := json.Unmarshal([]byte(rawDry), &dryRep); err != nil {
			t.Fatalf("decode HTTP dry GCReport: %v", err)
		}
		if !dryRep.DryRun || dryRep.DeletedBlobs != 1 || dryRep.ReclaimedBytes != 320 {
			t.Fatalf("unexpected HTTP dry GCReport: %+v", dryRep)
		}

		rawReal := runHTTPCLI("sync", "gc", "--keep-snapshots", "1", "--json")
		var realRep syncfolder.GCReport
		if err := json.Unmarshal([]byte(rawReal), &realRep); err != nil {
			t.Fatalf("decode HTTP real GCReport: %v", err)
		}
		if realRep.DryRun || !realRep.SnapshotCompacted || realRep.RetainedSnapshots != 1 ||
			realRep.DeletedChunks < 2 || realRep.DeletedBlobs != 1 || realRep.ReclaimedBytes <= 320 {
			t.Fatalf("unexpected HTTP real GCReport: %+v", realRep)
		}
		if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
			t.Fatal("expected orphan blob deleted via HTTP server mode CLI GC")
		}
	})
}
