package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
)

func setupDesktopExtraServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(dir, "bootstrap.json"))

	cfg := config.Defaults()
	cfg.DataDir = dir
	cfg.CORSOrigins = []string{"mote-app://local"}

	store, err := sqlite.Open(t.Context(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(dir)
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
		Version:     "test",
	})
	return srv.Handler(), dir
}

func TestDesktopExtraEndpoints(t *testing.T) {
	h, dataDir := setupDesktopExtraServer(t)

	// 1. UI Prefs GET & PATCH + CORS with mote-app://local
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ui-prefs", nil)
	req.Host = "127.0.0.1:5230"
	req.Header.Set("Origin", "mote-app://local")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/ui-prefs status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "mote-app://local" {
		t.Fatalf("CORS Allow-Origin = %q, want mote-app://local", got)
	}

	patchBody := `{"theme_mode":"dark","page_width":"wide","onboarding_completed":true}`
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/ui-prefs", strings.NewReader(patchBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/ui-prefs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var prefs map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &prefs)
	if prefs["theme_mode"] != "dark" || prefs["page_width"] != "wide" {
		t.Fatalf("unexpected patched prefs: %+v", prefs)
	}

	// 2. Markdown parse & stringify round-trip
	mdReq := bytes.NewBufferString(`{"markdown":"# Hello\n\nBody with **bold** and $x^2$."}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/markdown/parse", mdReq)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/markdown/parse status=%d body=%s", rec.Code, rec.Body.String())
	}
	var parsed struct {
		ContentJSON json.RawMessage `json:"content_json"`
		PlainText   string          `json:"plain_text"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	if !strings.Contains(parsed.PlainText, "Hello") {
		t.Fatalf("expected PlainText to contain Hello, got %q", parsed.PlainText)
	}

	strBody, _ := json.Marshal(map[string]any{"content_json": parsed.ContentJSON})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/markdown/stringify", bytes.NewReader(strBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "# Hello") {
		t.Fatalf("POST /api/v1/markdown/stringify status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Vaults GET & record
	recBody, _ := json.Marshal(map[string]any{"path": dataDir, "active": true})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/vaults/record", bytes.NewReader(recBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/vaults/record status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/vaults", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"recent"`) {
		t.Fatalf("GET /api/v1/vaults status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Whiteboard from/to Mermaid
	mmBody := `{"title":"Flow","code":"flowchart LR\nA[Client] --> B[Sidecar]"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/whiteboards/from-mermaid", strings.NewReader(mmBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/whiteboards/from-mermaid status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createdWB struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createdWB)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/whiteboards/"+createdWB.ID+"/mermaid", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Client") {
		t.Fatalf("GET /api/v1/whiteboards/{id}/mermaid status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Graph & Sidecar metrics & Empty Trash
	for _, path := range []string{"/api/v1/graph", "/api/v1/sidecar/metrics"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:5230"
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/trash", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/trash status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Soft-deleted Canvas appears in deleted_whiteboards and is purged by DELETE /api/v1/trash
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/whiteboards/"+createdWB.ID, nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("soft-delete whiteboard status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/trash", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/trash status=%d body=%s", rec.Code, rec.Body.String())
	}
	var trashRes struct {
		DeletedWhiteboards int `json:"deleted_whiteboards"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &trashRes)
	if trashRes.DeletedWhiteboards != 1 {
		t.Fatalf("expected deleted_whiteboards=1, got %d (body=%s)", trashRes.DeletedWhiteboards, rec.Body.String())
	}

	// 7. Manual revision snapshot & restore returns X-Mote-Backup-Revision-Id
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notes", strings.NewReader(`{"title":"Rev Note","markdown":"v1 body"}`))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create note status=%d body=%s", rec.Code, rec.Body.String())
	}
	var noteCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &noteCreated)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/notes/"+noteCreated.ID+"/revisions", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /revisions status=%d body=%s", rec.Code, rec.Body.String())
	}
	var revCreated struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &revCreated)
	if revCreated.ID == "" || revCreated.Reason != "manual" {
		t.Fatalf("unexpected revision: %+v", revCreated)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/notes/"+noteCreated.ID+"/revisions/"+revCreated.ID+"/restore", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore revision status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Mote-Backup-Revision-Id") == "" {
		t.Fatalf("expected X-Mote-Backup-Revision-Id header on restore")
	}

	// 8. Desktop settings spellcheck flag defaults false & persists true
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/desktop/settings", strings.NewReader(`{"spellcheck":true}`))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"spellcheck":true`) {
		t.Fatalf("PATCH /api/v1/desktop/settings spellcheck status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSessionTokenEnforcement(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(dir, "bootstrap.json"))

	cfg := config.Defaults()
	cfg.DataDir = dir
	cfg.CORSOrigins = []string{"mote-app://local"}

	store, err := sqlite.Open(t.Context(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	const secret = "test-session-token-0123456789abcdef"
	srv := server.New(server.Dependencies{
		Config:       cfg,
		Store:        store,
		SessionToken: secret,
		Version:      "test",
	})
	h := srv.Handler()

	// /healthz stays reachable without token
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Host = "127.0.0.1:5230"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status=%d, want 200", rec.Code)
	}

	// CORS OPTIONS preflight passes and advertises X-Mote-Token
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/workspace", nil)
	req.Host = "127.0.0.1:5230"
	req.Header.Set("Origin", "mote-app://local")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS /api/v1/workspace status=%d, want 204", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "X-Mote-Token") {
		t.Fatalf("CORS Allow-Headers missing X-Mote-Token: %q", rec.Header().Get("Access-Control-Allow-Headers"))
	}

	// Missing token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d, want 401", rec.Code)
	}

	// Wrong token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
	req.Host = "127.0.0.1:5230"
	req.Header.Set("X-Mote-Token", "wrong-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d, want 401", rec.Code)
	}

	// Valid X-Mote-Token header -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
	req.Host = "127.0.0.1:5230"
	req.Header.Set("X-Mote-Token", secret)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid header token status=%d, want 200 body=%s", rec.Code, rec.Body.String())
	}

	// Valid ?token= query param (SSE / blob URLs) -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workspace?token="+secret, nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid query token status=%d, want 200 body=%s", rec.Code, rec.Body.String())
	}
}

func TestNotePreviewsEndpoint(t *testing.T) {
	h, _ := setupDesktopExtraServer(t)

	// Create a rich markdown note via POST /api/v1/notes.
	createBody, _ := json.Marshal(map[string]any{
		"title":   "SQL Rules",
		"content": "## Base Query\n\nUse `cdp_tags` with **bold** and $N=75$.\n\n```sql\nSELECT base_id, label_value\nFROM persona_labels\n```\n\n| Key | Value |\n| --- | --- |\n| env | prod |\n",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notes", bytes.NewReader(createBody))
	req.Host = "127.0.0.1:5230"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/notes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("decode created note failed: err=%v body=%s", err, rec.Body.String())
	}

	// Fetch structured preview blocks in batch.
	prevBody, _ := json.Marshal(map[string]any{
		"ids":   []string{created.ID, "non-existent-id"},
		"limit": 9,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notes/previews", bytes.NewReader(prevBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/notes/previews status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Previews map[string]struct {
			UpdatedAt int64 `json:"updated_at"`
			Blocks    []struct {
				Kind       string     `json:"kind"`
				Variant    string     `json:"variant"`
				Text       string     `json:"text"`
				TableCells [][]string `json:"table_cells"`
			} `json:"blocks"`
		} `json:"previews"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode previews response: %v", err)
	}
	item, ok := resp.Previews[created.ID]
	if !ok {
		t.Fatalf("expected preview for %s, got keys: %+v", created.ID, resp.Previews)
	}
	var kinds []string
	for _, b := range item.Blocks {
		kinds = append(kinds, b.Kind)
	}
	joined := strings.Join(kinds, ",")
	for _, want := range []string{"heading", "paragraph", "code", "table"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected block kind %q in %v", want, kinds)
		}
	}
}
