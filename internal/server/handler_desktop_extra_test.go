package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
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

func TestNotePreviewsBatchCacheInvalidationAndDeletedExclusion(t *testing.T) {
	h, _ := setupDesktopExtraServer(t)

	createNote := func(title, content string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"title": title, "content": content})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/notes", bytes.NewReader(body))
		req.Host = "127.0.0.1:5230"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("create note %q status=%d body=%s", title, rec.Code, rec.Body.String())
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" {
			t.Fatalf("decode created note failed: err=%v body=%s", err, rec.Body.String())
		}
		return out.ID
	}

	type previewResp struct {
		Previews map[string]struct {
			UpdatedAt int64 `json:"updated_at"`
			Blocks    []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"blocks"`
		} `json:"previews"`
	}

	fetchPreviews := func(ids []string, limit int) previewResp {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"ids": ids, "limit": limit})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/notes/previews", bytes.NewReader(body))
		req.Host = "127.0.0.1:5230"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/notes/previews status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp previewResp
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode previews response: %v", err)
		}
		return resp
	}

	idA := createNote("Alpha", "First version alpha body")
	idB := createNote("Beta", "Beta note paragraph")

	// 1. Batch retrieval (with duplicate ID and missing ID) populates cache.
	first := fetchPreviews([]string{idA, idB, idA, "missing-id"}, 9)
	if len(first.Previews) != 2 {
		t.Fatalf("expected 2 previews, got %d (%+v)", len(first.Previews), first.Previews)
	}
	if len(first.Previews[idA].Blocks) == 0 || !strings.Contains(first.Previews[idA].Blocks[0].Text, "First version alpha") {
		t.Fatalf("unexpected alpha preview: %+v", first.Previews[idA])
	}
	if len(first.Previews[idB].Blocks) == 0 || !strings.Contains(first.Previews[idB].Blocks[0].Text, "Beta note paragraph") {
		t.Fatalf("unexpected beta preview: %+v", first.Previews[idB])
	}

	// 2. Repeated request hits cache and returns identical payload.
	cached := fetchPreviews([]string{idA, idB}, 9)
	if cached.Previews[idA].UpdatedAt != first.Previews[idA].UpdatedAt || cached.Previews[idA].Blocks[0].Text != first.Previews[idA].Blocks[0].Text {
		t.Fatalf("expected cached preview to match first response: got %+v vs %+v", cached.Previews[idA], first.Previews[idA])
	}

	// 3. Rapid same-millisecond update still monotonically bumps updated_at and invalidates cached preview.
	patchBody, _ := json.Marshal(map[string]any{"content": "Second version updated alpha"})
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/notes/"+idA, bytes.NewReader(patchBody))
	req.Host = "127.0.0.1:5230"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/notes/%s status=%d body=%s", idA, rec.Code, rec.Body.String())
	}

	afterUpdate := fetchPreviews([]string{idA, idB}, 9)
	if len(afterUpdate.Previews[idA].Blocks) == 0 || !strings.Contains(afterUpdate.Previews[idA].Blocks[0].Text, "Second version updated alpha") {
		t.Fatalf("expected updated preview after PATCH, got %+v", afterUpdate.Previews[idA])
	}
	if afterUpdate.Previews[idA].UpdatedAt <= first.Previews[idA].UpdatedAt {
		t.Fatalf("expected updated_at to advance: before=%d after=%d", first.Previews[idA].UpdatedAt, afterUpdate.Previews[idA].UpdatedAt)
	}

	// 4. Soft-deleting note B excludes it from preview results even though it was previously cached.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/notes/"+idB, nil)
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/notes/%s status=%d body=%s", idB, rec.Code, rec.Body.String())
	}

	afterDelete := fetchPreviews([]string{idA, idB}, 9)
	if _, exists := afterDelete.Previews[idB]; exists {
		t.Fatalf("expected soft-deleted note %s to be excluded from previews, got %+v", idB, afterDelete.Previews[idB])
	}
	if _, exists := afterDelete.Previews[idA]; !exists {
		t.Fatalf("expected active note %s to remain in previews", idA)
	}
}

type countingPreviewStore struct {
	*db.SQLStore
	metaCalls atomic.Int64
	rowCalls  atomic.Int64
}

func (c *countingPreviewStore) ListNotePreviewMeta(ctx context.Context, ids []string) (map[string]db.PreviewNoteMeta, error) {
	c.metaCalls.Add(1)
	return c.SQLStore.ListNotePreviewMeta(ctx, ids)
}

func (c *countingPreviewStore) ListNotePreviewRows(ctx context.Context, ids []string) (map[string]db.PreviewNoteRow, error) {
	c.rowCalls.Add(1)
	return c.SQLStore.ListNotePreviewRows(ctx, ids)
}

func TestNotePreviewsTwoPhaseMetaCacheSkipsContentReadsOnHit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(dir, "bootstrap.json"))

	cfg := config.Defaults()
	cfg.DataDir = dir

	baseStore, err := sqlite.Open(t.Context(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = baseStore.Close() })

	cs := &countingPreviewStore{SQLStore: baseStore}
	ls, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(cs, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(cs, broker)
	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       cs,
		Broker:      broker,
		BlobService: blobSvc,
		NoteOps:     ops,
		Version:     "test",
	})
	h := srv.Handler()

	createBody, _ := json.Marshal(map[string]any{"title": "Cached", "content": "Warm body text"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notes", bytes.NewReader(createBody))
	req.Host = "127.0.0.1:5230"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("create note status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	fetch := func() {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"ids": []string{created.ID}, "limit": 9})
		r := httptest.NewRequest(http.MethodPost, "/api/v1/notes/previews", bytes.NewReader(body))
		r.Host = "127.0.0.1:5230"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("previews status=%d body=%s", w.Code, w.Body.String())
		}
	}

	// Cold call reads meta + rows once.
	fetch()
	if cs.metaCalls.Load() != 1 || cs.rowCalls.Load() != 1 {
		t.Fatalf("cold call counts: meta=%d rows=%d, want 1/1", cs.metaCalls.Load(), cs.rowCalls.Load())
	}

	// Warm call checks meta only and skips ListNotePreviewRows completely.
	fetch()
	if cs.metaCalls.Load() != 2 || cs.rowCalls.Load() != 1 {
		t.Fatalf("warm call counts: meta=%d rows=%d, want 2/1", cs.metaCalls.Load(), cs.rowCalls.Load())
	}

	// Immediate back-to-back update without sleep must advance updated_at and trigger a fresh row read.
	patchBody, _ := json.Marshal(map[string]any{"content": "Updated body text"})
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/notes/"+created.ID, bytes.NewReader(patchBody))
	req.Host = "127.0.0.1:5230"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}

	fetch()
	if cs.metaCalls.Load() != 3 || cs.rowCalls.Load() != 2 {
		t.Fatalf("post-update call counts: meta=%d rows=%d, want 3/2", cs.metaCalls.Load(), cs.rowCalls.Load())
	}
}

func TestHandleGetGraphUnified(t *testing.T) {
	h, _ := setupDesktopExtraServer(t)

	// Empty graph must serialize non-null JSON arrays for nodes and edges.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/graph", nil)
	req.Host = "127.0.0.1:5230"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/graph status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"edges":[]`) || !strings.Contains(rec.Body.String(), `"nodes":[]`) {
		t.Fatalf("expected non-null empty arrays in graph payload, got %s", rec.Body.String())
	}

	// Create visible note, embedded whiteboard, and hidden folder + child note/collection/whiteboard.
	postJSON := func(path, body string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Host = "127.0.0.1:5230"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusCreated && w.Code != http.StatusOK {
			t.Fatalf("POST %s status=%d body=%s", path, w.Code, w.Body.String())
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.ID
	}

	visibleNoteID := postJSON("/api/v1/notes", `{"title":"Visible Note"}`)
	embeddedWBID := postJSON("/api/v1/whiteboards", `{"title":"Embedded Canvas","is_embedded":true}`)
	hiddenFolderID := postJSON("/api/v1/folders", `{"name":"Secret Folder","hidden":true}`)
	hiddenChildNoteID := postJSON("/api/v1/notes", `{"title":"Secret Child","folder_id":"`+hiddenFolderID+`"}`)
	hiddenChildColID := postJSON("/api/v1/collections", `{"name":"Secret Collection","folder_id":"`+hiddenFolderID+`"}`)
	hiddenChildWBID := postJSON("/api/v1/whiteboards", `{"title":"Secret Canvas","folder_id":"`+hiddenFolderID+`"}`)

	fetchGraphIDs := func(path string) map[string]bool {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1:5230"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, w.Code, w.Body.String())
		}
		var res struct {
			Nodes []struct {
				ID string `json:"id"`
			} `json:"nodes"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal graph: %v", err)
		}
		ids := make(map[string]bool, len(res.Nodes))
		for _, n := range res.Nodes {
			ids[n.ID] = true
		}
		return ids
	}

	defaultIDs := fetchGraphIDs("/api/v1/graph")
	if !defaultIDs[visibleNoteID] {
		t.Fatalf("expected visible note %s in default graph", visibleNoteID)
	}
	for name, excludedID := range map[string]string{
		"embedded whiteboard":       embeddedWBID,
		"hidden-folder note":        hiddenChildNoteID,
		"hidden-folder collection":  hiddenChildColID,
		"hidden-folder whiteboard":  hiddenChildWBID,
	} {
		if defaultIDs[excludedID] {
			t.Fatalf("expected %s (%s) to be excluded from default graph", name, excludedID)
		}
	}

	allIDs := fetchGraphIDs("/api/v1/graph?include_hidden=1")
	if allIDs[embeddedWBID] {
		t.Fatalf("expected embedded whiteboard %s to remain excluded even with include_hidden=1", embeddedWBID)
	}
	for name, includedID := range map[string]string{
		"hidden-folder note":       hiddenChildNoteID,
		"hidden-folder collection": hiddenChildColID,
		"hidden-folder whiteboard": hiddenChildWBID,
	} {
		if !allIDs[includedID] {
			t.Fatalf("expected %s (%s) in graph when include_hidden=1", name, includedID)
		}
	}
}

func TestUIPrefsSyncSplitAndTombstone(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	store, err := sqlite.Open(t.Context(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnableSyncCapture(t.Context(), "dev_prefs_test"); err != nil {
		t.Fatalf("EnableSyncCapture: %v", err)
	}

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
	h := srv.Handler()

	doReq := func(method, body string) map[string]any {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, "/api/v1/ui-prefs", strings.NewReader(body))
		} else {
			r = httptest.NewRequest(method, "/api/v1/ui-prefs", nil)
		}
		r.Host = "127.0.0.1:5230"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s /api/v1/ui-prefs status=%d body=%s", method, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode ui-prefs: %v", err)
		}
		return out
	}

	// Patch a mix of synced workspace prefs and device-local prefs.
	got := doReq(http.MethodPatch, `{
		"theme_mode": "dark",
		"home_note_id": "note-home-1",
		"page_width": "wide",
		"note_page_widths": {"note-1": "full", "note-2": "wide"},
		"shortcuts": {"new_note": "CmdOrCtrl+Shift+N"},
		"sidebar_width": 310,
		"sidebar_collapsed": false
	}`)
	if got["theme_mode"] != "dark" || got["home_note_id"] != "note-home-1" || got["page_width"] != "wide" {
		t.Fatalf("unexpected synced prefs response: %+v", got)
	}
	if got["sidebar_width"] != float64(310) || got["sidebar_collapsed"] != false {
		t.Fatalf("unexpected local prefs response: %+v", got)
	}

	// Verify synced keys landed in workspace_prefs + sync_outbox, while device-local keys did NOT.
	wsPrefs, err := ops.ListWorkspacePrefs(t.Context())
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	for _, wantKey := range []string{
		"theme_mode",
		"home_note_id",
		"page_width",
		"shortcuts",
		"note_page_width:note-1",
		"note_page_width:note-2",
	} {
		if _, ok := wsPrefs[wantKey]; !ok {
			t.Fatalf("expected synced key %q in workspace_prefs, got %+v", wantKey, wsPrefs)
		}
	}
	for _, localOnly := range []string{"sidebar_width", "sidebar_collapsed"} {
		if _, ok := wsPrefs[localOnly]; ok {
			t.Fatalf("device-local key %q must NOT be written to workspace_prefs", localOnly)
		}
	}

	entries, err := store.ListSyncOutbox(t.Context(), 100)
	if err != nil {
		t.Fatalf("ListSyncOutbox: %v", err)
	}
	outboxKeys := map[string]db.SyncOpType{}
	for _, e := range entries {
		if e.EntityType == db.SyncEntityWorkspacePref {
			outboxKeys[e.EntityID] = e.OpType
		}
	}
	if outboxKeys["home_note_id"] != db.SyncOpUpsert || outboxKeys["note_page_width:note-1"] != db.SyncOpUpsert {
		t.Fatalf("expected sync_outbox upserts for synced prefs, got %+v", outboxKeys)
	}

	// Clearing home_note_id and removing note-2 width must tombstone them in workspace_prefs.
	afterDel := doReq(http.MethodPatch, `{"home_note_id": null, "note_page_widths": {"note-1": "standard"}}`)
	if _, exists := afterDel["home_note_id"]; exists {
		t.Fatalf("expected cleared home_note_id absent from effective prefs, got %+v", afterDel)
	}
	widths, _ := afterDel["note_page_widths"].(map[string]any)
	if len(widths) != 1 || widths["note-1"] != "standard" {
		t.Fatalf("unexpected note_page_widths after update: %+v", widths)
	}

	wsAfter, err := ops.ListWorkspacePrefs(t.Context())
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after delete: %v", err)
	}
	if _, exists := wsAfter["home_note_id"]; exists {
		t.Fatalf("expected home_note_id deleted from workspace_prefs")
	}
	if _, exists := wsAfter["note_page_width:note-2"]; exists {
		t.Fatalf("expected note_page_width:note-2 deleted from workspace_prefs")
	}

	// Re-reading GET /api/v1/ui-prefs must match identically (no disk resurrection).
	reloaded := doReq(http.MethodGet, "")
	if _, exists := reloaded["home_note_id"]; exists {
		t.Fatalf("home_note_id resurrected on GET: %+v", reloaded)
	}
	if reloaded["theme_mode"] != "dark" || reloaded["sidebar_width"] != float64(310) {
		t.Fatalf("unexpected reloaded prefs: %+v", reloaded)
	}
}
