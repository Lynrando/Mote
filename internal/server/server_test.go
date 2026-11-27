package server_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupTestServer(t *testing.T) (*server.Server, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := &config.Config{
		Addr:         "127.0.0.1:5230",
		DataDir:      dataDir,
		MaxBlobMB:    10,
		ThumbCacheMB: 16,
	}
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}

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
	return srv, ts
}

func TestHealthzMetaWorkspaceAndFullRESTFlow(t *testing.T) {
	_, ts := setupTestServer(t)

	// 1. /healthz
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz failed: %v", err)
	}
	var hz map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&hz)
	_ = resp.Body.Close()
	if hz["ok"] != true {
		t.Fatalf("expected ok:true, got %v", hz)
	}

	// 2. /api/v1/meta
	resp, err = http.Get(ts.URL + "/api/v1/meta")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/v1/meta failed: %v", err)
	}
	var meta map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&meta)
	_ = resp.Body.Close()
	if meta["app"] != "mote" || meta["mode"] != "local" || meta["mcp_endpoint"] != "/mcp" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// 3. Create folder + note WITHOUT X-Mote-Device-Id header (removed in local-first refactor)
	fResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/folders", map[string]any{
		"name": "Design",
		"icon": "📐",
	})
	if fResp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d", fResp.StatusCode)
	}
	var folder struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(fResp.Body).Decode(&folder)
	_ = fResp.Body.Close()

	nResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":     "Quiet Paper",
		"content":   "Calm layout specs #ui #design",
		"folder_id": folder.ID,
		"pinned":    true,
	})
	if nResp.StatusCode != http.StatusCreated {
		t.Fatalf("create note status=%d", nResp.StatusCode)
	}
	var note struct {
		ID          string          `json:"id"`
		ContentJSON json.RawMessage `json:"content_json"`
		Pinned      bool            `json:"pinned"`
		Tags        []string        `json:"tags"`
	}
	_ = json.NewDecoder(nResp.Body).Decode(&note)
	_ = nResp.Body.Close()
	if note.ID == "" || !note.Pinned || len(note.Tags) != 2 || !strings.Contains(string(note.ContentJSON), `"type":"doc"`) {
		t.Fatalf("unexpected created note: %+v", note)
	}

	// 4. PATCH note content_json + clear folder_id to root
	pResp := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/notes/"+note.ID, map[string]any{
		"title":        "Quiet Paper v2",
		"folder_id":    nil,
		"set_placement": true,
		"content_json": map[string]any{
			"type": "doc",
			"content": []any{
				map[string]any{
					"type":    "paragraph",
					"content": []any{map[string]any{"type": "text", "text": "Updated native Tiptap body"}},
				},
			},
		},
	})
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("patch note status=%d", pResp.StatusCode)
	}
	var patched map[string]any
	_ = json.NewDecoder(pResp.Body).Decode(&patched)
	_ = pResp.Body.Close()
	if patched["folder_id"] != nil || patched["plain_text"] != "Updated native Tiptap body" {
		t.Fatalf("unexpected patched note: %+v", patched)
	}

	// 5. GET /api/v1/workspace (notes MUST NOT include content_json)
	wsResp, err := http.Get(ts.URL + "/api/v1/workspace")
	if err != nil || wsResp.StatusCode != http.StatusOK {
		t.Fatalf("workspace failed: %v", err)
	}
	var ws map[string]any
	_ = json.NewDecoder(wsResp.Body).Decode(&ws)
	_ = wsResp.Body.Close()
	notesSlice := ws["notes"].([]any)
	if len(notesSlice) != 1 {
		t.Fatalf("expected 1 workspace note, got %d", len(notesSlice))
	}
	firstNote := notesSlice[0].(map[string]any)
	if _, hasContentJSON := firstNote["content_json"]; hasContentJSON {
		t.Fatal("NoteSummary in /api/v1/workspace must omit content_json")
	}

	// 6. GET /api/v1/notes/{id}/export/md & GET /api/v1/export/zip
	mdResp, err := http.Get(ts.URL + "/api/v1/notes/" + note.ID + "/export/md")
	if err != nil || mdResp.StatusCode != http.StatusOK {
		t.Fatalf("export md failed: %v", err)
	}
	mdBytes, _ := io.ReadAll(mdResp.Body)
	_ = mdResp.Body.Close()
	if !strings.Contains(string(mdBytes), "Updated native Tiptap body") {
		t.Fatalf("unexpected md export: %s", string(mdBytes))
	}

	zipResp, err := http.Get(ts.URL + "/api/v1/export/zip")
	if err != nil || zipResp.StatusCode != http.StatusOK {
		t.Fatalf("export zip failed: %v", err)
	}
	zipBytes, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) == 0 {
		t.Fatalf("invalid exported zip: err=%v files=%d", err, len(zr.File))
	}
}

func TestBlobMultipartRawRangeAndThumbEndpoints(t *testing.T) {
	_, ts := setupTestServer(t)

	// Build a PNG image
	img := image.NewRGBA(image.Rect(0, 0, 600, 300))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	// 1. Multipart upload
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	part, _ := mw.CreateFormFile("file", "cover.png")
	_, _ = part.Write(pngBuf.Bytes())
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/blobs", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := ts.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("multipart upload failed: err=%v status=%d", err, resp.StatusCode)
	}
	var up struct {
		SHA256 string `json:"sha256"`
		URL    string `json:"url"`
		Width  *int   `json:"width"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&up)
	_ = resp.Body.Close()
	if up.SHA256 == "" || up.URL != "/api/v1/blobs/"+up.SHA256 || up.Width == nil || *up.Width != 600 {
		t.Fatalf("unexpected upload response: %+v", up)
	}

	// 2. Range GET
	rReq, _ := http.NewRequest(http.MethodGet, ts.URL+up.URL, nil)
	rReq.Header.Set("Range", "bytes=0-15")
	rResp, err := ts.Client().Do(rReq)
	if err != nil || rResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %v %d", err, rResp.StatusCode)
	}
	partBytes, _ := io.ReadAll(rResp.Body)
	_ = rResp.Body.Close()
	if len(partBytes) != 16 {
		t.Fatalf("expected 16 range bytes, got %d", len(partBytes))
	}

	// 3. Thumbnail ?thumb=w400
	tResp, err := http.Get(ts.URL + up.URL + "?thumb=w400")
	if err != nil || tResp.StatusCode != http.StatusOK || tResp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb fetch failed: err=%v status=%d ct=%s", err, tResp.StatusCode, tResp.Header.Get("Content-Type"))
	}
	_ = tResp.Body.Close()
}

func TestSSEEventsAndSecurityGuardrails(t *testing.T) {
	srv, ts := setupTestServer(t)
	srv.SetSSEKeepaliveInterval(120 * time.Millisecond)

	// 1. Foreign Origin blocked (403), local Vite Origin allowed (200)
	badOriginReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/meta", nil)
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginResp, err := ts.Client().Do(badOriginReq)
	if err != nil || badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin, got %v %d", err, badOriginResp.StatusCode)
	}
	_ = badOriginResp.Body.Close()

	viteReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/meta", nil)
	viteReq.Header.Set("Origin", "http://localhost:5173")
	viteResp, err := ts.Client().Do(viteReq)
	if err != nil || viteResp.StatusCode != http.StatusOK || viteResp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("expected localhost dev CORS allowed, got err=%v status=%d acao=%q", err, viteResp.StatusCode, viteResp.Header.Get("Access-Control-Allow-Origin"))
	}
	_ = viteResp.Body.Close()

	// 2. DNS-Rebinding Host header rejected with 403
	hostRec := httptest.NewRecorder()
	hostReq := httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil)
	hostReq.Host = "attacker.example:5230"
	srv.Handler().ServeHTTP(hostRec, hostReq)
	if hostRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Host header, got %d", hostRec.Code)
	}

	// 3. POST /mcp rejects non-JSON Content-Type (415)
	mcpReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader("foo=bar"))
	mcpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mcpResp, err := ts.Client().Do(mcpReq)
	if err != nil || mcpResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for non-JSON POST /mcp, got err=%v status=%d", err, mcpResp.StatusCode)
	}
	_ = mcpResp.Body.Close()

	// 4. SSE /api/v1/events receives change event upon write
	sseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE connect failed: %v", err)
	}
	defer sseResp.Body.Close()

	reader := bufio.NewReader(sseResp.Body)
	// Read initial ": connected" comment so subscription is confirmed active.
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ":") {
		t.Fatalf("expected initial SSE comment, got %q err=%v", line, err)
	}

	// Trigger a note write
	cResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":   "SSE Test",
		"content": "live broadcast",
	})
	_ = cResp.Body.Close()

	sawChange := false
	for i := 0; i < 20; i++ {
		l, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(l, "data: ") && strings.Contains(l, `"entity":"note"`) {
			sawChange = true
			break
		}
	}
	if !sawChange {
		t.Fatal("expected SSE event: change with entity=note")
	}
}

func doJSONReq(t *testing.T, client *http.Client, method, url string, body any) *http.Response {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(method, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	return resp
}
