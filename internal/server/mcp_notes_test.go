package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type tokenAuth struct {
	expected string
}

func (a tokenAuth) Authenticate(r *http.Request) (*server.Principal, error) {
	if r.Header.Get("Authorization") != "Bearer "+a.expected {
		return nil, errors.New("invalid token")
	}
	return &server.Principal{Subject: "token-user", AuthMode: "token"}, nil
}

func TestMCPEndpointSecurityAndMetaDiscovery(t *testing.T) {
	env := setupTestEnv(t, "127.0.0.1:5230", []string{"http://localhost:5173"}, nil)
	h := env.srv.Handler()

	// 1. /api/v1/meta advertises mcp_endpoint: "/mcp"
	recMeta := doReq(h, http.MethodGet, "/api/v1/meta", nil, nil)
	if recMeta.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/meta failed: %d", recMeta.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(recMeta.Body.Bytes(), &meta)
	if meta["mcp_endpoint"] != "/mcp" {
		t.Fatalf("expected mcp_endpoint=/mcp, got %+v", meta)
	}

	// 2. HostGuard blocks DNS Rebinding on /mcp
	reqBadHost := httptest.NewRequest(http.MethodPost, "http://evil.example/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	reqBadHost.Header.Set("Content-Type", "application/json")
	recBadHost := httptest.NewRecorder()
	h.ServeHTTP(recBadHost, reqBadHost)
	if recBadHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad Host on /mcp, got %d", recBadHost.Code)
	}

	// 3. Disallowed Origin blocked on /mcp
	recBadOrigin := doReq(h, http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{
		"Content-Type": "application/json",
		"Origin":       "https://attacker.example",
	})
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad Origin on /mcp, got %d", recBadOrigin.Code)
	}

	// 4. Form / text/plain Content-Type blocked on POST /mcp (415 CSRF protection)
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data"} {
		hdrs := map[string]string{}
		if ct != "" {
			hdrs["Content-Type"] = ct
		}
		recCT := doReq(h, http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), hdrs)
		if recCT.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for Content-Type=%q on POST /mcp, got %d", ct, recCT.Code)
		}
	}

	// 5. Native/CLI MCP client WITHOUT Origin and WITHOUT X-Mote-Device-Id succeeds!
	recInit := doReq(h, http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`), map[string]string{
		"Content-Type": "application/json",
	})
	if recInit.Code != http.StatusOK {
		t.Fatalf("POST /mcp initialize without X-Mote-Device-Id failed: %d %s", recInit.Code, recInit.Body.String())
	}
	sid := recInit.Header().Get(mcp.HeaderSessionID)
	if sid == "" {
		t.Fatal("expected Mcp-Session-Id from /mcp initialize")
	}

	// 6. GET /mcp -> 405, DELETE /mcp -> 204
	recGet := doReq(h, http.MethodGet, "/mcp", nil, nil)
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp expected 405, got %d", recGet.Code)
	}
	recDel := doReq(h, http.MethodDelete, "/mcp", nil, map[string]string{mcp.HeaderSessionID: sid})
	if recDel.Code != http.StatusNoContent {
		t.Fatalf("DELETE /mcp expected 204, got %d", recDel.Code)
	}

	// 7. AuthMiddleware enforces Authenticator on /mcp too!
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	cfg.DB.DSN = dataDir + "/auth.db"
	_ = cfg.Finalize()
	st, err := sqlite.Open(t.Context(), cfg.DB.DSN)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()
	loc, _ := local.New("local", dataDir, false)
	reg := storage.NewRegistry()
	_ = reg.Register(loc, false)
	_ = reg.SetDefault("local")
	hb := hub.New()
	authSrv := server.New(server.Dependencies{
		Config:        cfg,
		Store:         st,
		Registry:      reg,
		Hub:           hb,
		SyncService:   syncsvc.NewService(st, hb, 30),
		CRDTService:   crdt.NewService(st, hb, 30),
		BlobService:   blob.NewService(st, reg, cfg.MaxBlobBytes(), 30, cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		Authenticator: tokenAuth{expected: "secret-v1-token"},
	})
	recUnauth := doReq(authSrv.Handler(), http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{
		"Content-Type": "application/json",
	})
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when Authenticator rejects /mcp, got %d", recUnauth.Code)
	}
	recAuthed := doReq(authSrv.Handler(), http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer secret-v1-token",
	})
	if recAuthed.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid Bearer token on /mcp, got %d %s", recAuthed.Code, recAuthed.Body.String())
	}
}

func TestRESTNotesFoldersTagsCoexistWithCRDT(t *testing.T) {
	env := setupTestEnv(t, "127.0.0.1:5230", nil, nil)
	h := env.srv.Handler()
	devHdr := map[string]string{
		"X-Mote-Device-Id": "rest-dev-1",
		"Content-Type":     "application/json",
	}

	// Write without X-Mote-Device-Id rejected with 403
	recNoDev := doReq(h, http.MethodPost, "/api/v1/notes", strings.NewReader(`{"content":"hi"}`), map[string]string{"Content-Type": "application/json"})
	if recNoDev.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/notes without device id expected 403, got %d", recNoDev.Code)
	}

	// Create folder
	recFolder := doReq(h, http.MethodPost, "/api/v1/folders", strings.NewReader(`{"name":"Projects/Mote","icon":"🚀"}`), devHdr)
	if recFolder.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/folders failed: %d %s", recFolder.Code, recFolder.Body.String())
	}

	// Create note
	recNote := doReq(h, http.MethodPost, "/api/v1/notes", strings.NewReader(`{"title":"Quick Note","content":"Hello #cli world","folder":"Projects/Mote","tags":["go"]}`), devHdr)
	if recNote.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/notes failed: %d %s", recNote.Code, recNote.Body.String())
	}
	var note struct {
		ID      string `json:"id"`
		ShortID string `json:"short_id"`
	}
	_ = json.Unmarshal(recNote.Body.Bytes(), &note)
	if note.ID == "" {
		t.Fatalf("missing note ID: %s", recNote.Body.String())
	}

	// Verify existing /api/v1/notes/{id}/crdt/state route coexists cleanly and returns real Yjs update!
	recCRDT := doReq(h, http.MethodGet, "/api/v1/notes/"+note.ID+"/crdt/state?after_seq=0", nil, nil)
	if recCRDT.Code != http.StatusOK {
		t.Fatalf("GET crdt/state failed: %d %s", recCRDT.Code, recCRDT.Body.String())
	}
	var crdtState crdt.StateResponse
	_ = json.Unmarshal(recCRDT.Body.Bytes(), &crdtState)
	if len(crdtState.Updates) != 1 {
		t.Fatalf("expected 1 real Yjs update created by POST /api/v1/notes, got %d", len(crdtState.Updates))
	}

	// Append, patch, get, search, delete, restore
	recApp := doReq(h, http.MethodPost, "/api/v1/notes/"+note.ShortID+"/append", strings.NewReader(`{"text":"Appended line"}`), devHdr)
	if recApp.Code != http.StatusOK || !strings.Contains(recApp.Body.String(), "Appended line") {
		t.Fatalf("POST append failed: %d %s", recApp.Code, recApp.Body.String())
	}

	recPatch := doReq(h, http.MethodPatch, "/api/v1/notes/"+note.ShortID, strings.NewReader(`{"pinned":true,"add_tags":["pinned-tag"]}`), devHdr)
	if recPatch.Code != http.StatusOK || !strings.Contains(recPatch.Body.String(), `"pinned":true`) {
		t.Fatalf("PATCH note failed: %d %s", recPatch.Code, recPatch.Body.String())
	}

	recSearch := doReq(h, http.MethodGet, "/api/v1/notes?q=Appended&tag=cli", nil, nil)
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), note.ID) {
		t.Fatalf("GET /api/v1/notes?q= failed: %d %s", recSearch.Code, recSearch.Body.String())
	}

	recDel := doReq(h, http.MethodDelete, "/api/v1/notes/"+note.ShortID, nil, devHdr)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE note failed: %d %s", recDel.Code, recDel.Body.String())
	}

	recRest := doReq(h, http.MethodPost, "/api/v1/notes/"+note.ShortID+"/restore", bytes.NewReader(nil), devHdr)
	if recRest.Code != http.StatusOK || strings.Contains(recRest.Body.String(), `"deleted_at":`) {
		t.Fatalf("POST restore failed: %d %s", recRest.Code, recRest.Body.String())
	}

	recTags := doReq(h, http.MethodGet, "/api/v1/tags", nil, nil)
	if recTags.Code != http.StatusOK || !strings.Contains(recTags.Body.String(), "pinned-tag") {
		t.Fatalf("GET /api/v1/tags failed: %d %s", recTags.Code, recTags.Body.String())
	}

	recFolders := doReq(h, http.MethodGet, "/api/v1/folders", nil, nil)
	if recFolders.Code != http.StatusOK || !strings.Contains(recFolders.Body.String(), "Projects/Mote") {
		t.Fatalf("GET /api/v1/folders failed: %d %s", recFolders.Code, recFolders.Body.String())
	}

	recDelFolder := doReq(h, http.MethodDelete, "/api/v1/folders/_?ref=Projects/Mote", nil, devHdr)
	if recDelFolder.Code != http.StatusOK {
		t.Fatalf("DELETE folder failed: %d %s", recDelFolder.Code, recDelFolder.Body.String())
	}
}
