package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

func TestRelayHTTPHandlersAndFolderSyncMutualExclusion(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	syncDir := filepath.Join(t.TempDir(), "folder-sync")

	// Minimal fake peer HTTP relay endpoint.
	const testToken = "tok_server_handler_secret_xyz"
	const testCode = "pair_server_code_9876"
	peerMux := http.NewServeMux()
	peerMux.HandleFunc("POST /api/v1/relay/inspect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true,"expires_in_seconds":120,"remote_note_count":2,"remote_entity_count":2,"remote_label":"Test Peer"}`))
	})
	peerMux.HandleFunc("POST /api/v1/relay/exchange", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"` + testToken + `","device_id":"dev_srv_relay"}`))
	})
	peerMux.HandleFunc("GET /api/v1/relay/pull", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ops":[],"next_cursor":0,"has_more":false}`))
	})
	peerMux.HandleFunc("POST /api/v1/relay/push", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"applied":0,"cursor":0}`))
	})
	peerMux.HandleFunc("POST /api/v1/relay/revoke", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	peerSrv := httptest.NewServer(peerMux)
	defer peerSrv.Close()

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

	ls, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)
	ops.SetDataDir(dataDir)
	ops.SetBlobService(blobSvc)

	syncMgr, err := syncfolder.New(syncfolder.Options{
		Store:     store,
		DataDir:   dataDir,
		DeviceID:  "dev_srv_relay",
		KDFParams: &syncfolder.Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("syncfolder.New: %v", err)
	}
	defer syncMgr.Close()

	relayMgr, err := syncfolder.NewRelayManager(syncfolder.RelayOptions{
		Store:       store,
		DataDir:     dataDir,
		DeviceID:    "dev_srv_relay",
		SyncManager: syncMgr,
		NoteOps:     ops,
		BlobService: blobSvc,
	})
	if err != nil {
		t.Fatalf("NewRelayManager: %v", err)
	}
	defer relayMgr.Close()

	srv := New(Dependencies{
		Config:       cfg,
		Store:        store,
		Broker:       broker,
		BlobService:  blobSvc,
		NoteOps:      ops,
		SyncManager:  syncMgr,
		RelayManager: relayMgr,
		Version:      "1.0.1-test",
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
	rec := doReq(http.MethodGet, "/api/v1/sync/relay/status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET relay status = %d (%s)", rec.Code, rec.Body.String())
	}
	var st syncfolder.RelayStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Enabled || st.State != syncfolder.StateDisabled {
		t.Fatalf("expected disabled relay status, got %+v", st)
	}

	// 2. Sync now while disabled -> 400.
	rec = doReq(http.MethodPost, "/api/v1/sync/relay/now", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST relay now while disabled = %d, want 400", rec.Code)
	}

	// 3. Prepare pair -> 200.
	rec = doReq(http.MethodPost, "/api/v1/sync/relay/prepare", map[string]any{
		"endpoint": peerSrv.URL,
		"code":     testCode,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST relay prepare = %d (%s)", rec.Code, rec.Body.String())
	}
	var preview syncfolder.RelayPairPreview
	_ = json.Unmarshal(rec.Body.Bytes(), &preview)
	if !preview.Valid || preview.RemoteNoteCount != 2 {
		t.Fatalf("unexpected prepare preview: %+v", preview)
	}

	// 4. Connect with code -> 200, and response body must NEVER leak token.
	rec = doReq(http.MethodPost, "/api/v1/sync/relay/connect", map[string]any{
		"endpoint": peerSrv.URL,
		"code":     testCode,
		"mode":     "merge",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST relay connect = %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), testToken) {
		t.Fatalf("relay connect response leaked bearer token")
	}

	// 5. Sync now -> 200.
	rec = doReq(http.MethodPost, "/api/v1/sync/relay/now", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST relay now = %d (%s)", rec.Code, rec.Body.String())
	}

	// 6. Enabling folder sync via PUT /api/v1/sync/config automatically disconnects relay (mutual exclusion).
	rec = doReq(http.MethodPut, "/api/v1/sync/config", map[string]any{
		"sync_dir":   syncDir,
		"enabled":    true,
		"passphrase": "folder-sync-pass-1234",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/sync/config = %d (%s)", rec.Code, rec.Body.String())
	}
	if relayMgr.Enabled() {
		t.Fatalf("expected RelayManager disconnected when folder sync enabled")
	}
	if !syncMgr.Enabled() {
		t.Fatalf("expected folder sync enabled")
	}

	// 7. Reconnect via token, then DELETE /api/v1/sync/relay.
	rec = doReq(http.MethodPost, "/api/v1/sync/relay/connect", map[string]any{
		"endpoint": peerSrv.URL,
		"token":    testToken,
		"mode":     "merge",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST relay connect token = %d (%s)", rec.Code, rec.Body.String())
	}
	if syncMgr.Enabled() {
		t.Fatalf("expected folder sync disabled when relay reconnected")
	}

	rec = doReq(http.MethodDelete, "/api/v1/sync/relay", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE relay = %d (%s)", rec.Code, rec.Body.String())
	}
	if relayMgr.Enabled() {
		t.Fatalf("expected relay disabled after DELETE")
	}
}
