package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
		Store:    store,
		DataDir:  dataDir,
		DeviceID: "srv_test_dev",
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
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": dataDir, "enabled": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT same-as-data-dir = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 4. PUT /api/v1/sync/config pointing at a regular file -> 400.
	badFile := filepath.Join(t.TempDir(), "not-dir.txt")
	_ = os.WriteFile(badFile, []byte("x"), 0o644)
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": badFile, "enabled": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT file path = %d, want 400", rec.Code)
	}

	// 5. Create a note, then PUT valid syncDir -> 200 & pushes baseline ops.
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Server Sync Note", Content: "Body"}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{"sync_dir": syncDir, "enabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT valid sync_dir = %d (%s)", rec.Code, rec.Body.String())
	}
	var actionRes syncActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &actionRes); err != nil {
		t.Fatalf("decode config response: %v", err)
	}
	if !actionRes.Status.Enabled || actionRes.Report == nil || actionRes.Report.PushedOps == 0 {
		t.Fatalf("expected enabled sync + pushed ops, got %+v", actionRes)
	}

	// 6. GET /api/v1/meta reports sync_enabled=true and sync_dir.
	rec = doReq(http.MethodGet, "/api/v1/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/meta = %d", rec.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if meta["sync_enabled"] != true || meta["sync_dir"] == "" {
		t.Fatalf("expected meta sync_enabled=true and sync_dir, got %+v", meta)
	}

	// 7. POST /api/v1/sync/now -> 200.
	rec = doReq(http.MethodPost, "/api/v1/sync/now", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/sync/now = %d (%s)", rec.Code, rec.Body.String())
	}

	// 8. Disable via PUT enabled=false -> 200 & returns to disabled.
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
