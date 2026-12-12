package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

func TestSyncEndpointsLifecycleAndValidation(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	syncDir := filepath.Join(t.TempDir(), "cloud-sync")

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

	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)
	syncMgr, err := syncfolder.New(syncfolder.Options{
		Store:     store,
		DataDir:   dataDir,
		DeviceID:  "srv_test_dev",
		KDFParams: &syncfolder.Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("syncfolder.New: %v", err)
	}
	defer syncMgr.Close()

	srv := New(Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		NoteOps:     ops,
		SyncManager: syncMgr,
		Version:     "test",
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. Initial status is disabled.
	rec := doReq(http.MethodGet, "/api/v1/sync/status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sync/status = %d (%s)", rec.Code, rec.Body.String())
	}
	var st syncfolder.SyncStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.Enabled || st.State != syncfolder.StateDisabled {
		t.Fatalf("expected disabled sync status, got %+v", st)
	}

	// 2. POST /api/v1/sync/now while disabled -> 400.
	rec = doReq(http.MethodPost, "/api/v1/sync/now", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/v1/sync/now while disabled = %d, want 400", rec.Code)
	}

	// 3. PUT /api/v1/sync/config pointing at dataDir itself -> 400.
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": dataDir, "enabled": true, "passphrase": "server-sync-pass-123"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT same-as-data-dir = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 4. PUT /api/v1/sync/config pointing at a regular file -> 400.
	badFile := filepath.Join(t.TempDir(), "not-dir.txt")
	_ = os.WriteFile(badFile, []byte("x"), 0o644)
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": badFile, "enabled": true, "passphrase": "server-sync-pass-123"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT file path = %d, want 400", rec.Code)
	}

	// 5. PUT /api/v1/sync/config on empty dir without passphrase -> 400.
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": syncDir, "enabled": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT without passphrase = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 6. Create a note, then PUT valid syncDir + passphrase -> 200, pushes encrypted baseline & returns recovery key.
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Server Sync Note", Content: "Body"}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{
		"sync_dir":   syncDir,
		"enabled":    true,
		"passphrase": "server-sync-pass-123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT valid sync_dir = %d (%s)", rec.Code, rec.Body.String())
	}
	var actionRes syncActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &actionRes); err != nil {
		t.Fatalf("decode config response: %v", err)
	}
	if !actionRes.Status.Enabled || !actionRes.Status.Encrypted || actionRes.Status.Locked || actionRes.Report == nil || actionRes.Report.PushedOps == 0 {
		t.Fatalf("expected enabled encrypted sync + pushed ops, got %+v", actionRes)
	}
	if !strings.HasPrefix(actionRes.RecoveryKey, "MOTE-") {
		t.Fatalf("expected one-time recovery_key on initial setup, got %q", actionRes.RecoveryKey)
	}
	recKey := actionRes.RecoveryKey

	// 7. GET /api/v1/meta reports sync_enabled=true and sync_dir.
	rec = doReq(http.MethodGet, "/api/v1/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/meta = %d", rec.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if meta["sync_enabled"] != true || meta["sync_dir"] == "" {
		t.Fatalf("expected meta sync_enabled=true and sync_dir, got %+v", meta)
	}

	// 8. POST /api/v1/sync/lock -> 200 (StateLocked); POST /api/v1/sync/now while locked -> 423.
	rec = doReq(http.MethodPost, "/api/v1/sync/lock", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/lock = %d (%s)", rec.Code, rec.Body.String())
	}
	var lockRes syncActionResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &lockRes)
	if !lockRes.Status.Locked || lockRes.Status.State != syncfolder.StateLocked {
		t.Fatalf("expected locked status, got %+v", lockRes.Status)
	}

	rec = doReq(http.MethodPost, "/api/v1/sync/now", nil)
	if rec.Code != http.StatusLocked {
		t.Fatalf("POST /api/v1/sync/now while locked = %d, want 423 (%s)", rec.Code, rec.Body.String())
	}

	// 9. POST /api/v1/sync/unlock with wrong credential -> 401; with recovery key -> 200.
	rec = doReq(http.MethodPost, "/api/v1/sync/unlock", map[string]any{"credential": "wrong-passphrase"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/v1/sync/unlock wrong cred = %d, want 401", rec.Code)
	}
	rec = doReq(http.MethodPost, "/api/v1/sync/unlock", map[string]any{"credential": recKey})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/unlock recovery key = %d (%s)", rec.Code, rec.Body.String())
	}

	// 10. POST /api/v1/sync/passphrase rotates passphrase & recovery key in O(1).
	rec = doReq(http.MethodPost, "/api/v1/sync/passphrase", map[string]any{
		"new_passphrase":  "rotated-server-pass-456",
		"rotate_recovery": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/passphrase = %d (%s)", rec.Code, rec.Body.String())
	}
	var rotRes syncActionResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &rotRes)
	if rotRes.RecoveryKey == "" || rotRes.RecoveryKey == recKey {
		t.Fatalf("expected new rotated recovery_key, got %q", rotRes.RecoveryKey)
	}

	// 11. POST /api/v1/sync/now -> 200.
	rec = doReq(http.MethodPost, "/api/v1/sync/now", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/now = %d (%s)", rec.Code, rec.Body.String())
	}

	// 12. Disable via PUT enabled=false -> 200 & returns to disabled.
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &actionRes); err != nil {
		t.Fatalf("decode disable response: %v", err)
	}
	if actionRes.Status.Enabled {
		t.Fatalf("expected sync disabled, got %+v", actionRes.Status)
	}
}

func TestSyncGCEndpointLifecycleDryRunAndLocked(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	syncDir := filepath.Join(t.TempDir(), "server-gc-vault")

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

	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)
	syncMgr, err := syncfolder.New(syncfolder.Options{
		Store:             store,
		DataDir:           dataDir,
		DeviceID:          "srv_gc_dev",
		KDFParams:         &syncfolder.Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
		SnapshotThreshold: 500,
	})
	if err != nil {
		t.Fatalf("syncfolder.New: %v", err)
	}
	defer syncMgr.Close()

	srv := New(Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		NoteOps:     ops,
		SyncManager: syncMgr,
		Version:     "test",
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. POST /api/v1/sync/gc while disabled -> 400.
	rec := doReq(http.MethodPost, "/api/v1/sync/gc", map[string]any{"dry_run": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/v1/sync/gc while disabled = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 2. Configure sync folder, push 2 notes across 2 chunks, and stage an orphan .moteblob.
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "GC Note 1", Content: "First"}); err != nil {
		t.Fatalf("CreateNote 1: %v", err)
	}
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{
		"sync_dir":   syncDir,
		"enabled":    true,
		"passphrase": "server-gc-passphrase-123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/sync/config = %d (%s)", rec.Code, rec.Body.String())
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "GC Note 2", Content: "Second"}); err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	rec = doReq(http.MethodPost, "/api/v1/sync/now", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/now = %d (%s)", rec.Code, rec.Body.String())
	}

	orphanBlobPath := filepath.Join(syncDir, "blobs", "ab", "cd", strings.Repeat("a", 64)+syncfolder.BlobFileExt)
	if err := os.MkdirAll(filepath.Dir(orphanBlobPath), 0o755); err != nil {
		t.Fatalf("MkdirAll orphan blob: %v", err)
	}
	if err := os.WriteFile(orphanBlobPath, bytes.Repeat([]byte("B"), 200), 0o644); err != nil {
		t.Fatalf("WriteFile orphan blob: %v", err)
	}

	// 3. Lock sync -> POST /api/v1/sync/gc must return 423 Locked.
	rec = doReq(http.MethodPost, "/api/v1/sync/lock", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/lock = %d", rec.Code)
	}
	rec = doReq(http.MethodPost, "/api/v1/sync/gc", map[string]any{})
	if rec.Code != http.StatusLocked {
		t.Fatalf("POST /api/v1/sync/gc while locked = %d, want 423 (%s)", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/v1/sync/unlock", map[string]any{"credential": "server-gc-passphrase-123"})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/unlock = %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Dry-run GC reports orphan blob without deleting it.
	rec = doReq(http.MethodPost, "/api/v1/sync/gc", map[string]any{"dry_run": true, "keep_snapshots": 2})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/gc dry_run = %d (%s)", rec.Code, rec.Body.String())
	}
	var dryRep syncfolder.GCReport
	if err := json.Unmarshal(rec.Body.Bytes(), &dryRep); err != nil {
		t.Fatalf("decode dry GCReport: %v", err)
	}
	if !dryRep.DryRun || dryRep.DeletedBlobs != 1 || dryRep.ReclaimedBytes != 200 {
		t.Fatalf("unexpected dry GCReport: %+v", dryRep)
	}
	if _, err := os.Stat(orphanBlobPath); err != nil {
		t.Fatalf("expected orphan blob to remain on disk after dry-run: %v", err)
	}

	// 5. Real GC compacts snapshot, prunes chunks & orphan blob, and reclaims bytes!
	rec = doReq(http.MethodPost, "/api/v1/sync/gc", map[string]any{"dry_run": false, "keep_snapshots": 2})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/gc real = %d (%s)", rec.Code, rec.Body.String())
	}
	var realRep syncfolder.GCReport
	if err := json.Unmarshal(rec.Body.Bytes(), &realRep); err != nil {
		t.Fatalf("decode real GCReport: %v", err)
	}
	if realRep.DryRun || !realRep.SnapshotCompacted || realRep.RetainedSnapshots != 1 ||
		realRep.DeletedChunks < 2 || realRep.DeletedBlobs != 1 || realRep.ReclaimedBytes <= 200 {
		t.Fatalf("unexpected real GCReport: %+v", realRep)
	}
	if _, err := os.Stat(orphanBlobPath); !os.IsNotExist(err) {
		t.Fatalf("expected orphan blob deleted after real GC")
	}
}
