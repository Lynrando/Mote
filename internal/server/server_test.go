package server_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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

	// 1. / returns concise JSON service info (no embedded HTML SPA)
	rootResp, err := http.Get(ts.URL + "/")
	if err != nil || rootResp.StatusCode != http.StatusOK {
		t.Fatalf("/ failed: err=%v", err)
	}
	var rootInfo map[string]any
	_ = json.NewDecoder(rootResp.Body).Decode(&rootInfo)
	_ = rootResp.Body.Close()
	if rootInfo["app"] != "mote" || rootInfo["ui"] != "native" {
		t.Fatalf("unexpected / JSON service info: %+v", rootInfo)
	}

	// 1b. /healthz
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
		"title":     "Calm Paper",
		"content":   "Calm layout specs #literal",
		"tags":      []string{"ui", "design"},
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
		"title":        "Calm Paper v2",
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

	// 5. Trigger a template write and verify SSE emits entity=template
	tResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/templates", map[string]any{
		"name":          "SSE 模板",
		"scope":         "note",
		"title_pattern": "{{date}} SSE",
		"content":       "模板正文",
	})
	if tResp.StatusCode != http.StatusCreated {
		t.Fatalf("create template status=%d", tResp.StatusCode)
	}
	_ = tResp.Body.Close()

	sawTplChange := false
	for i := 0; i < 20; i++ {
		l, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(l, "data: ") && strings.Contains(l, `"entity":"template"`) {
			sawTplChange = true
			break
		}
	}
	if !sawTplChange {
		t.Fatal("expected SSE event: change with entity=template")
	}
}

func TestTemplatesRESTEndpoints(t *testing.T) {
	_, ts := setupTestServer(t)

	// 1. Fresh GET /api/v1/workspace has 0 legacy global templates.
	wsResp, err := http.Get(ts.URL + "/api/v1/workspace")
	if err != nil || wsResp.StatusCode != http.StatusOK {
		t.Fatalf("workspace failed: %v", err)
	}
	var ws map[string]any
	_ = json.NewDecoder(wsResp.Body).Decode(&ws)
	_ = wsResp.Body.Close()
	if tplSlice, ok := ws["templates"].([]any); !ok || len(tplSlice) != 0 {
		t.Fatalf("expected 0 templates in fresh workspace, got %#v", ws["templates"])
	}

	// 2. Create a Collection with Status + Priority properties, then exercise Collection Template REST endpoints.
	colResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections", map[string]any{
		"name":     "Product Roadmap",
		"template": "blank",
	})
	if colResp.StatusCode != http.StatusCreated {
		t.Fatalf("create collection status=%d", colResp.StatusCode)
	}
	var col noteops.CollectionDetail
	_ = json.NewDecoder(colResp.Body).Decode(&col)
	_ = colResp.Body.Close()

	p1 := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/properties", map[string]any{
		"name": "Status",
		"type": "status",
	})
	_ = p1.Body.Close()
	p2 := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/properties", map[string]any{
		"name":    "Priority",
		"type":    "select",
		"options": []string{"P0", "P1"},
	})
	_ = p2.Body.Close()

	// 3. POST /api/v1/collections/{id}/templates (with friendly properties + is_default)
	cResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/templates", map[string]any{
		"name":          "Feature Spec",
		"icon":          "📐",
		"description":   "Design doc",
		"title_pattern": "Feature Spec — {{date}}",
		"content":       "## Goals\n\n- [ ] Ship Mote templates",
		"properties": map[string]any{
			"Status":   "Not started",
			"Priority": "P1",
		},
		"is_default": true,
	})
	if cResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(cResp.Body)
		t.Fatalf("create collection template status=%d body=%s", cResp.StatusCode, string(body))
	}
	var created noteops.TemplateDetail
	_ = json.NewDecoder(cResp.Body).Decode(&created)
	_ = cResp.Body.Close()
	if created.ID == "" || created.Name != "Feature Spec" || !created.IsDefault || created.DatabaseID == nil || *created.DatabaseID != col.ID {
		t.Fatalf("unexpected created collection template: %+v", created)
	}

	// Verify GET /api/v1/workspace now includes the Collection template with JSON object content_json.
	wsResp2, _ := http.Get(ts.URL + "/api/v1/workspace")
	var ws2 map[string]any
	_ = json.NewDecoder(wsResp2.Body).Decode(&ws2)
	_ = wsResp2.Body.Close()
	tplSlice, ok := ws2["templates"].([]any)
	if !ok || len(tplSlice) != 1 {
		t.Fatalf("expected 1 collection template in workspace, got %#v", ws2["templates"])
	}
	firstTpl := tplSlice[0].(map[string]any)
	if _, isObj := firstTpl["content_json"].(map[string]any); !isObj {
		t.Fatalf("expected template content_json to be JSON object, got %T", firstTpl["content_json"])
	}

	// 4. GET /api/v1/collections/{id}/templates & GET/PATCH single template
	listResp, err := http.Get(ts.URL + "/api/v1/collections/" + col.ID + "/templates")
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("list collection templates failed: %v", err)
	}
	var listBody struct {
		Templates []map[string]any `json:"templates"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	_ = listResp.Body.Close()
	if len(listBody.Templates) != 1 {
		t.Fatalf("expected 1 template, got %d", len(listBody.Templates))
	}

	gResp, err := http.Get(ts.URL + "/api/v1/collections/" + col.ID + "/templates/" + created.ID)
	if err != nil || gResp.StatusCode != http.StatusOK {
		t.Fatalf("get collection template failed: %v", err)
	}
	_ = gResp.Body.Close()

	pResp := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/collections/"+col.ID+"/templates/"+created.ID, map[string]any{
		"name": "Feature Spec v2",
	})
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("patch collection template status=%d", pResp.StatusCode)
	}
	_ = pResp.Body.Close()

	// 5. Duplicate + set default + clear default
	dupResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/templates/"+created.ID+"/duplicate", nil)
	if dupResp.StatusCode != http.StatusCreated {
		t.Fatalf("duplicate collection template status=%d", dupResp.StatusCode)
	}
	var dupTpl noteops.TemplateDetail
	_ = json.NewDecoder(dupResp.Body).Decode(&dupTpl)
	_ = dupResp.Body.Close()
	if dupTpl.IsDefault || dupTpl.Name != "Feature Spec v2 (Copy)" {
		t.Fatalf("unexpected duplicate template: %+v", dupTpl)
	}

	setDefResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/templates/"+dupTpl.ID+"/default", nil)
	if setDefResp.StatusCode != http.StatusOK {
		t.Fatalf("set default status=%d", setDefResp.StatusCode)
	}
	_ = setDefResp.Body.Close()

	// 6. POST /api/v1/collections/{id}/templates/instantiate (uses current default dupTpl)
	instResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/collections/"+col.ID+"/templates/instantiate", map[string]any{
		"properties": map[string]any{"Priority": "P0"},
	})
	if instResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(instResp.Body)
		t.Fatalf("instantiate default collection template status=%d body=%s", instResp.StatusCode, string(body))
	}
	var instNote noteops.NoteDetail
	_ = json.NewDecoder(instResp.Body).Decode(&instNote)
	_ = instResp.Body.Close()
	if instNote.ID == "" || instNote.DatabaseID == nil || *instNote.DatabaseID != col.ID || !strings.Contains(instNote.Title, "Feature Spec") || instNote.Properties["Priority"] != "P0" {
		t.Fatalf("unexpected instantiated note: %+v", instNote)
	}

	// Clear default
	clrReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/collections/"+col.ID+"/templates/default", nil)
	clrResp, err := ts.Client().Do(clrReq)
	if err != nil || clrResp.StatusCode != http.StatusOK {
		t.Fatalf("clear default failed: err=%v status=%d", err, clrResp.StatusCode)
	}
	_ = clrResp.Body.Close()

	// 7. DELETE /api/v1/collections/{id}/templates/{id}
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/collections/"+col.ID+"/templates/"+created.ID, nil)
	delResp, err := ts.Client().Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete collection template failed: err=%v status=%d", err, delResp.StatusCode)
	}
	_ = delResp.Body.Close()

	afterDel, _ := http.Get(ts.URL + "/api/v1/collections/" + col.ID + "/templates/" + created.ID)
	if afterDel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", afterDel.StatusCode)
	}
	_ = afterDel.Body.Close()
}

func TestBacklinksRESTEndpointAndWorkspaceCounts(t *testing.T) {
	_, ts := setupTestServer(t)

	// Create folder and target note
	fResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/folders", map[string]any{"name": "Docs"})
	if fResp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d", fResp.StatusCode)
	}
	var folder struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(fResp.Body).Decode(&folder)
	_ = fResp.Body.Close()

	tResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":     "API Guide",
		"content":   "## Auth\n\nToken details",
		"folder_id": folder.ID,
	})
	if tResp.StatusCode != http.StatusCreated {
		t.Fatalf("create target status=%d", tResp.StatusCode)
	}
	var target noteops.NoteDetail
	_ = json.NewDecoder(tResp.Body).Decode(&target)
	_ = tResp.Body.Close()

	// Create source note linking to target with #Auth heading + an unresolved link
	sResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":   "Onboarding",
		"content": "Read [[Docs/API Guide#Auth]] and [[Missing Note]]",
	})
	if sResp.StatusCode != http.StatusCreated {
		t.Fatalf("create source status=%d", sResp.StatusCode)
	}
	var source noteops.NoteDetail
	_ = json.NewDecoder(sResp.Body).Decode(&source)
	_ = sResp.Body.Close()
	if len(source.Outlinks) != 2 || !source.Outlinks[0].Exists || source.Outlinks[1].Exists {
		t.Fatalf("unexpected source outlinks: %+v", source.Outlinks)
	}

	// GET /api/v1/notes/{id}/backlinks (supports unique short prefix)
	blResp, err := http.Get(ts.URL + "/api/v1/notes/" + target.ID[:18] + "/backlinks")
	if err != nil || blResp.StatusCode != http.StatusOK {
		t.Fatalf("GET backlinks failed: err=%v status=%d", err, blResp.StatusCode)
	}
	var blBody noteops.NoteBacklinksResult
	_ = json.NewDecoder(blResp.Body).Decode(&blBody)
	_ = blResp.Body.Close()
	if len(blBody.Backlinks) != 1 || blBody.Backlinks[0].NoteID != source.ID || blBody.Backlinks[0].Heading != "Auth" {
		t.Fatalf("unexpected backlinks payload: %+v", blBody)
	}
	if blBody.Outlinks == nil || len(blBody.Outlinks) != 0 {
		t.Fatalf("expected empty non-nil outlinks array on target, got %+v", blBody.Outlinks)
	}

	// GET /api/v1/notes/{id} includes backlinks
	gResp, err := http.Get(ts.URL + "/api/v1/notes/" + target.ID)
	if err != nil || gResp.StatusCode != http.StatusOK {
		t.Fatalf("GET target note failed: %v", err)
	}
	var gotTarget noteops.NoteDetail
	_ = json.NewDecoder(gResp.Body).Decode(&gotTarget)
	_ = gResp.Body.Close()
	if len(gotTarget.Backlinks) != 1 || gotTarget.Backlinks[0].NoteID != source.ID {
		t.Fatalf("expected backlinks on GET /api/v1/notes/{id}, got %+v", gotTarget.Backlinks)
	}

	// GET /api/v1/workspace includes backlink_counts
	wsResp, err := http.Get(ts.URL + "/api/v1/workspace")
	if err != nil || wsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET workspace failed: %v", err)
	}
	var ws noteops.WorkspaceSnapshotResponse
	_ = json.NewDecoder(wsResp.Body).Decode(&ws)
	_ = wsResp.Body.Close()
	if ws.BacklinkCounts[target.ID] != 1 {
		t.Fatalf("expected workspace backlink_counts[%s]=1, got %+v", target.ID, ws.BacklinkCounts)
	}

	// 404 on unknown note ID
	missResp, err := http.Get(ts.URL + "/api/v1/notes/nonexistent-id/backlinks")
	if err != nil || missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown backlinks id, got err=%v status=%d", err, missResp.StatusCode)
	}
	_ = missResp.Body.Close()
}

func TestPhase1EndpointsHeadingsRevisionsImportFetchAndDesktopSettings(t *testing.T) {
	_, ts := setupTestServer(t)

	// 1. Create a note with multi-column headings + toggleHeading and fetch GET /api/v1/notes/{id}/headings
	multiColDoc := json.RawMessage(`{
		"type": "doc",
		"content": [
			{"type": "heading", "attrs": {"level": 1}, "content": [{"type": "text", "text": "顶层标题"}]},
			{"type": "toggleHeading", "attrs": {"level": 2, "open": false}, "content": [
				{"type": "toggleHeadingSummary", "content": [{"type": "text", "text": "折叠小节"}]},
				{"type": "toggleHeadingContent", "content": [{"type": "paragraph", "content": [{"type": "text", "text": "正文"}]}]}
			]},
			{"type": "columnList", "attrs": {"columns": 2}, "content": [
				{"type": "column", "attrs": {"width": 50}, "content": [
					{"type": "heading", "attrs": {"level": 3}, "content": [{"type": "text", "text": "左栏小节"}]}
				]},
				{"type": "column", "attrs": {"width": 50}, "content": [
					{"type": "paragraph", "content": [{"type": "text", "text": "右栏"}]}
				]}
			]}
		]
	}`)
	createResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":        "Phase1 Note",
		"content_json": multiColDoc,
	})
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create note status=%d", createResp.StatusCode)
	}
	var note noteops.NoteDetail
	_ = json.NewDecoder(createResp.Body).Decode(&note)
	_ = createResp.Body.Close()

	hResp, err := http.Get(ts.URL + "/api/v1/notes/" + note.ID + "/headings")
	if err != nil || hResp.StatusCode != http.StatusOK {
		t.Fatalf("GET headings failed: err=%v status=%d", err, hResp.StatusCode)
	}
	var hPayload struct {
		Headings []struct {
			Text  string `json:"text"`
			Level int    `json:"level"`
			Kind  string `json:"kind"`
		} `json:"headings"`
	}
	_ = json.NewDecoder(hResp.Body).Decode(&hPayload)
	_ = hResp.Body.Close()
	if len(hPayload.Headings) != 3 ||
		hPayload.Headings[0].Text != "顶层标题" ||
		hPayload.Headings[1].Kind != "toggleHeading" ||
		hPayload.Headings[2].Text != "左栏小节" {
		t.Fatalf("unexpected headings payload: %+v", hPayload)
	}

	// 2. Revisions: PATCH note -> GET /revisions -> GET /revisions/{revId} -> POST /revisions/{revId}/restore
	patchResp := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/notes/"+note.ID, map[string]any{
		"title": "Phase1 Note Updated",
	})
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH note status=%d", patchResp.StatusCode)
	}
	_ = patchResp.Body.Close()

	revsResp, err := http.Get(ts.URL + "/api/v1/notes/" + note.ID + "/revisions")
	if err != nil || revsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET revisions failed: err=%v status=%d", err, revsResp.StatusCode)
	}
	var revsPayload struct {
		Revisions []noteops.NoteRevisionSummary `json:"revisions"`
	}
	_ = json.NewDecoder(revsResp.Body).Decode(&revsPayload)
	_ = revsResp.Body.Close()
	if len(revsPayload.Revisions) != 1 || revsPayload.Revisions[0].Title != "Phase1 Note" {
		t.Fatalf("unexpected revisions list: %+v", revsPayload)
	}
	revID := revsPayload.Revisions[0].ID

	revDetailResp, err := http.Get(ts.URL + "/api/v1/notes/" + note.ID + "/revisions/" + revID)
	if err != nil || revDetailResp.StatusCode != http.StatusOK {
		t.Fatalf("GET revision detail failed: err=%v status=%d", err, revDetailResp.StatusCode)
	}
	var revDetail noteops.NoteRevisionDetail
	_ = json.NewDecoder(revDetailResp.Body).Decode(&revDetail)
	_ = revDetailResp.Body.Close()
	if len(revDetail.ContentJSON) == 0 || !strings.Contains(string(revDetail.ContentJSON), "columnList") {
		t.Fatalf("expected full content_json in revision detail: %+v", revDetail)
	}

	restoreResp, err := ts.Client().Post(ts.URL+"/api/v1/notes/"+note.ID+"/revisions/"+revID+"/restore", "application/json", nil)
	if err != nil || restoreResp.StatusCode != http.StatusOK {
		t.Fatalf("POST restore revision failed: err=%v status=%d", err, restoreResp.StatusCode)
	}
	var restoredNote noteops.NoteDetail
	_ = json.NewDecoder(restoreResp.Body).Decode(&restoredNote)
	_ = restoreResp.Body.Close()
	if restoredNote.Title != "Phase1 Note" {
		t.Fatalf("expected restored title 'Phase1 Note', got %q", restoredNote.Title)
	}

	// 3. POST /api/v1/import/markdown & POST /api/v1/import/zip (multipart)
	impMDResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/import/markdown", map[string]any{
		"files": []map[string]any{
			{"path": "Vault/Alpha.md", "content": "---\ntags: [obsidian]\n---\nLink to [[Beta]]"},
			{"path": "Vault/Beta.md", "content": "Back to [[Alpha]]"},
		},
	})
	if impMDResp.StatusCode != http.StatusOK {
		t.Fatalf("POST import/markdown status=%d", impMDResp.StatusCode)
	}
	var impMDRes noteops.ImportResult
	_ = json.NewDecoder(impMDResp.Body).Decode(&impMDRes)
	_ = impMDResp.Body.Close()
	if impMDRes.FoldersCreated != 1 || impMDRes.NotesCreated != 2 || impMDRes.LinksResolved != 2 {
		t.Fatalf("unexpected import/markdown result: %+v", impMDRes)
	}

	// Build a zip with an image + markdown and upload via multipart/form-data
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	img.Set(0, 0, color.RGBA{R: 100, G: 150, B: 200, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fwImg, _ := zw.Create("assets/pic.png")
	_, _ = fwImg.Write(pngBuf.Bytes())
	fwMD, _ := zw.Create("Docs/PicNote.md")
	_, _ = fwMD.Write([]byte("![图](../assets/pic.png)\n\nSee [[Alpha]]"))
	_ = zw.Close()

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	part, _ := mw.CreateFormFile("file", "vault.zip")
	_, _ = part.Write(zipBuf.Bytes())
	_ = mw.Close()

	impZipReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/import/zip", &mpBuf)
	impZipReq.Header.Set("Content-Type", mw.FormDataContentType())
	impZipResp, err := ts.Client().Do(impZipReq)
	if err != nil || impZipResp.StatusCode != http.StatusOK {
		t.Fatalf("POST import/zip failed: err=%v status=%d", err, impZipResp.StatusCode)
	}
	var impZipRes noteops.ImportResult
	_ = json.NewDecoder(impZipResp.Body).Decode(&impZipRes)
	_ = impZipResp.Body.Close()
	if impZipRes.NotesCreated != 1 || impZipRes.BlobsCreated != 1 || impZipRes.LinksResolved != 1 {
		t.Fatalf("unexpected import/zip result: %+v", impZipRes)
	}

	// 4. POST /api/v1/blobs/fetch-url
	remoteImgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/img.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBuf.Bytes())
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>nope</html>"))
	}))
	defer remoteImgServer.Close()

	fetchOK := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/blobs/fetch-url", map[string]string{
		"url": remoteImgServer.URL + "/img.png",
	})
	if fetchOK.StatusCode != http.StatusCreated {
		t.Fatalf("POST blobs/fetch-url status=%d", fetchOK.StatusCode)
	}
	var fetchedBlob blob.UploadResult
	_ = json.NewDecoder(fetchOK.Body).Decode(&fetchedBlob)
	_ = fetchOK.Body.Close()
	if fetchedBlob.SHA256 == "" || fetchedBlob.MimeType != "image/png" || fetchedBlob.Width == nil || *fetchedBlob.Width != 12 {
		t.Fatalf("unexpected fetched blob: %+v", fetchedBlob)
	}

	fetchBadScheme := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/blobs/fetch-url", map[string]string{
		"url": "file:///etc/hosts",
	})
	if fetchBadScheme.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// scheme, got %d", fetchBadScheme.StatusCode)
	}
	_ = fetchBadScheme.Body.Close()

	fetchHTML := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/blobs/fetch-url", map[string]string{
		"url": remoteImgServer.URL + "/not-image",
	})
	if fetchHTML.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/html, got %d", fetchHTML.StatusCode)
	}
	_ = fetchHTML.Body.Close()

	// 5. GET / PATCH /api/v1/desktop/settings
	dsGet, err := http.Get(ts.URL + "/api/v1/desktop/settings")
	if err != nil || dsGet.StatusCode != http.StatusOK {
		t.Fatalf("GET desktop/settings failed: err=%v status=%d", err, dsGet.StatusCode)
	}
	var ds config.DesktopSettings
	_ = json.NewDecoder(dsGet.Body).Decode(&ds)
	_ = dsGet.Body.Close()
	if ds.QuickNoteHotkey != "Alt+Space" || !ds.HideOnClose || !ds.AutoLocalizeImages {
		t.Fatalf("unexpected default desktop settings: %+v", ds)
	}

	dsPatch := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/desktop/settings", map[string]any{
		"quicknote_hotkey":     "CmdOrCtrl+Shift+K",
		"hide_on_close":        false,
		"auto_localize_images": false,
	})
	if dsPatch.StatusCode != http.StatusOK {
		t.Fatalf("PATCH desktop/settings status=%d", dsPatch.StatusCode)
	}
	var dsUpdated config.DesktopSettings
	_ = json.NewDecoder(dsPatch.Body).Decode(&dsUpdated)
	_ = dsPatch.Body.Close()
	if dsUpdated.QuickNoteHotkey != "CmdOrCtrl+Shift+K" || dsUpdated.HideOnClose || dsUpdated.AutoLocalizeImages {
		t.Fatalf("unexpected updated desktop settings: %+v", dsUpdated)
	}
}

func TestWhiteboardRESTWorkspaceSSEAndZipExport(t *testing.T) {
	_, ts := setupTestServer(t)

	// 1. Empty workspace and list endpoints return [] (never null).
	wsResp0, err := http.Get(ts.URL + "/api/v1/workspace")
	if err != nil || wsResp0.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/workspace failed: err=%v", err)
	}
	var ws0 map[string]any
	_ = json.NewDecoder(wsResp0.Body).Decode(&ws0)
	_ = wsResp0.Body.Close()
	if wbs, ok := ws0["whiteboards"].([]any); !ok || len(wbs) != 0 {
		t.Fatalf("expected non-null empty whiteboards array in workspace, got %#v", ws0["whiteboards"])
	}

	listResp0, err := http.Get(ts.URL + "/api/v1/whiteboards")
	if err != nil || listResp0.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/whiteboards failed: err=%v", err)
	}
	var list0 map[string]any
	_ = json.NewDecoder(listResp0.Body).Decode(&list0)
	_ = listResp0.Body.Close()
	if wbs, ok := list0["whiteboards"].([]any); !ok || len(wbs) != 0 {
		t.Fatalf("expected non-null empty whiteboards array, got %#v", list0["whiteboards"])
	}

	// Open SSE stream to verify real-time whiteboard change events.
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/events failed: err=%v", err)
	}
	defer sseResp.Body.Close()

	type sseChangeEvent struct {
		Entity string `json:"entity"`
		ID     string `json:"id"`
		Action string `json:"action"`
		Seq    uint64 `json:"seq"`
	}
	sseEvents := make(chan sseChangeEvent, 16)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				var ev sseChangeEvent
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
					sseEvents <- ev
				}
			}
		}
	}()
	waitSSE := func(entity, id, action string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-sseEvents:
				if ev.Entity == entity && ev.ID == id && ev.Action == action {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE entity=%s id=%s action=%s", entity, id, action)
			}
		}
	}

	// Create folder for placement test.
	fResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/folders", map[string]any{"name": "Diagrams"})
	if fResp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d", fResp.StatusCode)
	}
	var folder struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(fResp.Body).Decode(&folder)
	_ = fResp.Body.Close()

	// 2. Reject invalid scene_json & XSS thumbnail_svg with 400.
	badSceneResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards", map[string]any{
		"title":      "Bad",
		"scene_json": []int{1, 2},
	})
	if badSceneResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for array scene_json, got %d", badSceneResp.StatusCode)
	}
	_ = badSceneResp.Body.Close()

	badSVGResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards", map[string]any{
		"title":         "XSS",
		"thumbnail_svg": `<svg onload="alert(1)"></svg>`,
	})
	if badSVGResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for XSS thumbnail_svg, got %d", badSVGResp.StatusCode)
	}
	_ = badSVGResp.Body.Close()

	// 3. POST /api/v1/whiteboards (standalone + embedded)
	thumbSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 80"><rect width="60" height="40"/></svg>`
	cResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards", map[string]any{
		"title":         "API Board",
		"folder_id":     folder.ID,
		"thumbnail_svg": thumbSVG,
		"pinned":        true,
		"scene_json": map[string]any{
			"version":  1,
			"viewport": map[string]any{"x": 0, "y": 0, "zoom": 1},
			"elements": []any{map[string]any{"id": "n1", "type": "rect"}},
		},
	})
	if cResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/whiteboards status=%d", cResp.StatusCode)
	}
	var wb struct {
		ID           string          `json:"id"`
		FolderID     *string         `json:"folder_id"`
		Title        string          `json:"title"`
		SceneJSON    json.RawMessage `json:"scene_json"`
		ThumbnailSVG string          `json:"thumbnail_svg"`
		Pinned       bool            `json:"pinned"`
		IsEmbedded   bool            `json:"is_embedded"`
		ElementCount int             `json:"element_count"`
		DeletedAt    *int64          `json:"deleted_at"`
	}
	_ = json.NewDecoder(cResp.Body).Decode(&wb)
	_ = cResp.Body.Close()
	if wb.ID == "" || wb.ElementCount != 1 || !wb.Pinned || wb.FolderID == nil || *wb.FolderID != folder.ID {
		t.Fatalf("unexpected created whiteboard: %+v", wb)
	}
	waitSSE("whiteboard", wb.ID, "upsert")

	embResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards", map[string]any{
		"title":       "Embedded Board",
		"is_embedded": true,
	})
	if embResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST embedded whiteboard status=%d", embResp.StatusCode)
	}
	var embWB struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(embResp.Body).Decode(&embWB)
	_ = embResp.Body.Close()
	waitSSE("whiteboard", embWB.ID, "upsert")

	// 4. GET /api/v1/whiteboards default omits embedded and omits scene_json; include_embedded=true returns both.
	l1, _ := http.Get(ts.URL + "/api/v1/whiteboards")
	var l1Body struct {
		Whiteboards []map[string]any `json:"whiteboards"`
	}
	_ = json.NewDecoder(l1.Body).Decode(&l1Body)
	_ = l1.Body.Close()
	if len(l1Body.Whiteboards) != 1 {
		t.Fatalf("expected 1 standalone whiteboard, got %d", len(l1Body.Whiteboards))
	}
	if _, hasScene := l1Body.Whiteboards[0]["scene_json"]; hasScene {
		t.Fatal("GET /api/v1/whiteboards summaries must omit scene_json")
	}
	if l1Body.Whiteboards[0]["thumbnail_svg"] != thumbSVG {
		t.Fatalf("expected thumbnail_svg in summary, got %v", l1Body.Whiteboards[0]["thumbnail_svg"])
	}

	l2, _ := http.Get(ts.URL + "/api/v1/whiteboards?include_embedded=true")
	var l2Body struct {
		Whiteboards []map[string]any `json:"whiteboards"`
	}
	_ = json.NewDecoder(l2.Body).Decode(&l2Body)
	_ = l2.Body.Close()
	if len(l2Body.Whiteboards) != 2 {
		t.Fatalf("expected 2 whiteboards with include_embedded=true, got %d", len(l2Body.Whiteboards))
	}

	// Workspace snapshot returns both active whiteboards (standalone & embedded) without scene_json.
	wsResp1, _ := http.Get(ts.URL + "/api/v1/workspace")
	var ws1 map[string]any
	_ = json.NewDecoder(wsResp1.Body).Decode(&ws1)
	_ = wsResp1.Body.Close()
	wsBoards := ws1["whiteboards"].([]any)
	if len(wsBoards) != 2 {
		t.Fatalf("expected 2 whiteboards in workspace snapshot, got %d", len(wsBoards))
	}
	if _, hasScene := wsBoards[0].(map[string]any)["scene_json"]; hasScene {
		t.Fatal("workspace whiteboards must omit scene_json")
	}

	// 5. GET /api/v1/whiteboards/{prefix} returns full scene_json.
	// Use 24-char prefix (past UUIDv7's 48-bit timestamp + version nibble) so back-to-back
	// same-millisecond creates never collide on the single random hex digit at index 15.
	gResp, err := http.Get(ts.URL + "/api/v1/whiteboards/" + wb.ID[:24])
	if err != nil || gResp.StatusCode != http.StatusOK {
		status := 0
		if gResp != nil {
			status = gResp.StatusCode
		}
		t.Fatalf("GET /api/v1/whiteboards/{prefix} failed: status=%d err=%v", status, err)
	}
	var gotFull map[string]any
	_ = json.NewDecoder(gResp.Body).Decode(&gotFull)
	_ = gResp.Body.Close()
	if _, hasScene := gotFull["scene_json"]; !hasScene {
		t.Fatal("GET /api/v1/whiteboards/{id} must include scene_json")
	}

	// 6. PATCH omitting folder_id keeps it; PATCH with explicit folder_id: null clears it.
	p1 := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/whiteboards/"+wb.ID, map[string]any{
		"title": "API Board Updated",
	})
	if p1.StatusCode != http.StatusOK {
		t.Fatalf("PATCH title status=%d", p1.StatusCode)
	}
	var p1Body map[string]any
	_ = json.NewDecoder(p1.Body).Decode(&p1Body)
	_ = p1.Body.Close()
	if p1Body["folder_id"] != folder.ID || p1Body["title"] != "API Board Updated" {
		t.Fatalf("expected folder_id preserved, got %+v", p1Body)
	}
	waitSSE("whiteboard", wb.ID, "upsert")

	p2 := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/whiteboards/"+wb.ID, map[string]any{
		"folder_id": nil,
	})
	if p2.StatusCode != http.StatusOK {
		t.Fatalf("PATCH clear folder_id status=%d", p2.StatusCode)
	}
	var p2Body map[string]any
	_ = json.NewDecoder(p2.Body).Decode(&p2Body)
	_ = p2.Body.Close()
	if p2Body["folder_id"] != nil {
		t.Fatalf("expected folder_id cleared to nil, got %+v", p2Body["folder_id"])
	}
	waitSSE("whiteboard", wb.ID, "upsert")

	// 7. Export ZIP includes _whiteboards/*.mote-board.json and .svg
	zipResp, err := http.Get(ts.URL + "/api/v1/export/zip")
	if err != nil || zipResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/export/zip failed: err=%v", err)
	}
	zipRaw, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zipRaw), int64(len(zipRaw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	boardJSONs, boardSVGs := 0, 0
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "_whiteboards/") && strings.HasSuffix(f.Name, ".mote-board.json") {
			boardJSONs++
		}
		if strings.HasPrefix(f.Name, "_whiteboards/") && strings.HasSuffix(f.Name, ".svg") {
			boardSVGs++
		}
	}
	if boardJSONs != 2 || boardSVGs != 1 {
		t.Fatalf("expected 2 board JSONs and 1 SVG in zip, got json=%d svg=%d", boardJSONs, boardSVGs)
	}

	// 8. Soft delete -> restore -> permanent delete
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/whiteboards/"+wb.ID, nil)
	delResp, err := ts.Client().Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE soft failed: err=%v", err)
	}
	var delBody map[string]any
	_ = json.NewDecoder(delResp.Body).Decode(&delBody)
	_ = delResp.Body.Close()
	if delBody["deleted_at"] == nil {
		t.Fatalf("expected deleted_at set on soft delete, got %+v", delBody)
	}
	waitSSE("whiteboard", wb.ID, "delete")

	resResp, err := http.Post(ts.URL+"/api/v1/whiteboards/"+wb.ID+"/restore", "application/json", nil)
	if err != nil || resResp.StatusCode != http.StatusOK {
		t.Fatalf("POST restore failed: err=%v", err)
	}
	var resBody map[string]any
	_ = json.NewDecoder(resResp.Body).Decode(&resBody)
	_ = resResp.Body.Close()
	if resBody["deleted_at"] != nil {
		t.Fatalf("expected deleted_at nil after restore, got %+v", resBody)
	}
	waitSSE("whiteboard", wb.ID, "upsert")

	permReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/whiteboards/"+wb.ID+"?permanent=true", nil)
	permResp, err := ts.Client().Do(permReq)
	if err != nil || permResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE permanent failed: err=%v", err)
	}
	_ = permResp.Body.Close()
	waitSSE("whiteboard", wb.ID, "delete")

	afterGone, _ := http.Get(ts.URL + "/api/v1/whiteboards/" + wb.ID)
	if afterGone.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after permanent delete, got %d", afterGone.StatusCode)
	}
	_ = afterGone.Body.Close()
}

func TestWhiteboardAttachDetachRESTAndServerInfoLifecycle(t *testing.T) {
	_, ts := setupTestServer(t)

	// 1. Create a folder, rename via ?ref= query (supports slash paths), create a note and whiteboard.
	fResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/folders", map[string]any{"name": "Eng/Infra"})
	if fResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/folders status=%d", fResp.StatusCode)
	}
	_ = fResp.Body.Close()

	renResp := doJSONReq(t, ts.Client(), http.MethodPatch, ts.URL+"/api/v1/folders/_?ref=Eng/Infra", map[string]any{"name": "Platform"})
	if renResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(renResp.Body)
		t.Fatalf("PATCH /api/v1/folders/_?ref=Eng/Infra status=%d body=%s", renResp.StatusCode, string(body))
	}
	var renamedFolder struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(renResp.Body).Decode(&renamedFolder)
	_ = renResp.Body.Close()
	if renamedFolder.Path != "Eng/Platform" {
		t.Fatalf("expected Eng/Platform after rename, got %q", renamedFolder.Path)
	}

	nResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/notes", map[string]any{
		"title":   "API Design",
		"content": "Endpoint contracts",
		"folder":  "Eng/Platform",
	})
	var note struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(nResp.Body).Decode(&note)
	_ = nResp.Body.Close()

	wbResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards", map[string]any{"title": "System Board"})
	var wb struct {
		ID              string   `json:"id"`
		AttachedNoteIDs []string `json:"attached_note_ids"`
	}
	_ = json.NewDecoder(wbResp.Body).Decode(&wb)
	_ = wbResp.Body.Close()
	if wb.AttachedNoteIDs == nil || len(wb.AttachedNoteIDs) != 0 {
		t.Fatalf("expected non-nil empty attached_note_ids, got %#v", wb.AttachedNoteIDs)
	}

	// 2. POST /api/v1/whiteboards/{id}/attach-note
	xVal, yVal := 120.0, 240.0
	attResp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/whiteboards/"+wb.ID+"/attach-note", map[string]any{
		"note_id":      note.ID[:18],
		"x":            xVal,
		"y":            yVal,
		"display_mode": "expanded",
	})
	if attResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(attResp.Body)
		t.Fatalf("attach-note status=%d body=%s", attResp.StatusCode, string(body))
	}
	var attached struct {
		ElementCount    int      `json:"element_count"`
		AttachedNoteIDs []string `json:"attached_note_ids"`
	}
	_ = json.NewDecoder(attResp.Body).Decode(&attached)
	_ = attResp.Body.Close()
	if attached.ElementCount != 1 || len(attached.AttachedNoteIDs) != 1 || attached.AttachedNoteIDs[0] != note.ID {
		t.Fatalf("unexpected attach-note response: %+v", attached)
	}

	// 3. GET /api/v1/workspace and GET /api/v1/whiteboards expose attached_note_ids
	wsResp, err := ts.Client().Get(ts.URL + "/api/v1/workspace")
	if err != nil || wsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/workspace err=%v", err)
	}
	wsRaw, _ := io.ReadAll(wsResp.Body)
	_ = wsResp.Body.Close()
	if !strings.Contains(string(wsRaw), `"attached_note_ids":["`+note.ID+`"]`) {
		t.Fatalf("expected attached_note_ids in /api/v1/workspace: %s", string(wsRaw))
	}

	// 4. DELETE /api/v1/whiteboards/{id}/attach-note/{noteId}
	detReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/whiteboards/"+wb.ID+"/attach-note/"+note.ID[:18], nil)
	detResp, err := ts.Client().Do(detReq)
	if err != nil || detResp.StatusCode != http.StatusOK {
		t.Fatalf("detach-note failed: err=%v", err)
	}
	detRaw, _ := io.ReadAll(detResp.Body)
	_ = detResp.Body.Close()
	if !strings.Contains(string(detRaw), `"attached_note_ids":[]`) {
		t.Fatalf("expected empty attached_note_ids array after detach: %s", string(detRaw))
	}

	// 5. ServeListener atomically writes <data_dir>/server.json on startup and deletes it on graceful shutdown.
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	_ = cfg.Finalize()
	st, err := sqlite.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()
	ls, _ := local.New(cfg.DataDir)
	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       st,
		Broker:      events.NewBroker(),
		BlobService: blob.NewService(st, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "test",
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srvCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.ServeListener(srvCtx, ln)
	}()

	var info *config.ServerInfo
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := config.ReadServerInfo(dataDir); err == nil {
			info = got
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if info == nil || info.URL != "http://"+ln.Addr().String() || info.PID != os.Getpid() {
		cancel()
		<-done
		t.Fatalf("expected server.json with URL http://%s and pid %d, got %+v", ln.Addr().String(), os.Getpid(), info)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeListener exit err: %v", err)
	}
	if _, err := os.Stat(cfg.ServerInfoPath()); !os.IsNotExist(err) {
		t.Fatalf("expected server.json removed after graceful shutdown, stat err=%v", err)
	}
}

func TestMCPPresignedBlobUploadChunkedAndURL(t *testing.T) {
	_, ts := setupTestServer(t)

	// Generate a valid 16x12 PNG in memory.
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	img.Set(0, 0, color.RGBA{R: 12, G: 120, B: 240, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	pngBytes := pngBuf.Bytes()

	callMCP := func(name string, args map[string]any) map[string]any {
		t.Helper()
		resp := doJSONReq(t, ts.Client(), http.MethodPost, ts.URL+"/mcp", map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		})
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("MCP %s status=%d", name, resp.StatusCode)
		}
		var env struct {
			Error  any `json:"error"`
			Result struct {
				IsError           bool           `json:"isError"`
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode MCP %s: %v", name, err)
		}
		if env.Error != nil || env.Result.IsError {
			t.Fatalf("MCP %s returned error: %+v", name, env)
		}
		return env.Result.StructuredContent
	}

	// 1. One-time presigned HTTP PUT upload URL
	ticketRes := callMCP("create_blob_upload_url", map[string]any{
		"content_type": "image/png",
		"filename":     "diagram.png",
	})
	uploadURL, _ := ticketRes["upload_url"].(string)
	if !strings.HasPrefix(uploadURL, ts.URL+"/api/v1/blobs/upload/mote_up_") {
		t.Fatalf("unexpected upload_url: %q", uploadURL)
	}

	putReq, _ := http.NewRequest(http.MethodPut, uploadURL, bytes.NewReader(pngBytes))
	putReq.Header.Set("Content-Type", "image/png")
	putResp, err := ts.Client().Do(putReq)
	if err != nil {
		t.Fatalf("PUT presigned upload: %v", err)
	}
	var putBlob blob.UploadResult
	_ = json.NewDecoder(putResp.Body).Decode(&putBlob)
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusCreated || putBlob.SHA256 == "" || putBlob.Width == nil || *putBlob.Width != 16 {
		t.Fatalf("PUT presigned upload failed: status=%d blob=%+v", putResp.StatusCode, putBlob)
	}

	// Reusing the same one-time URL MUST be rejected (401)
	reuseReq, _ := http.NewRequest(http.MethodPut, uploadURL, bytes.NewReader(pngBytes))
	reuseResp, err := ts.Client().Do(reuseReq)
	if err != nil {
		t.Fatalf("PUT reuse: %v", err)
	}
	_ = reuseResp.Body.Close()
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused ticket expected 401, got %d", reuseResp.StatusCode)
	}

	// 2. Multipart POST to a second presigned upload URL
	ticket2 := callMCP("create_blob_upload_url", map[string]any{"filename": "photo.png"})
	uploadURL2, _ := ticket2["upload_url"].(string)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "photo.png")
	_, _ = fw.Write(pngBytes)
	_ = mw.Close()
	postReq, _ := http.NewRequest(http.MethodPost, uploadURL2, &mp)
	postReq.Header.Set("Content-Type", mw.FormDataContentType())
	postResp, err := ts.Client().Do(postReq)
	if err != nil {
		t.Fatalf("POST multipart presigned upload: %v", err)
	}
	var postBlob blob.UploadResult
	_ = json.NewDecoder(postResp.Body).Decode(&postBlob)
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusCreated || postBlob.SHA256 != putBlob.SHA256 {
		t.Fatalf("multipart presigned upload mismatch: status=%d blob=%+v", postResp.StatusCode, postBlob)
	}

	// 3. Chunked base64 upload via upload_blob (chunk 0 -> chunk 1 final=true)
	mid := len(pngBytes) / 2
	c0 := callMCP("upload_blob", map[string]any{
		"chunk_base64": base64.StdEncoding.EncodeToString(pngBytes[:mid]),
		"chunk_index":  0,
		"content_type": "image/png",
	})
	uid, _ := c0["upload_id"].(string)
	if uid == "" || c0["completed"] != false {
		t.Fatalf("unexpected chunk 0 progress: %+v", c0)
	}
	c1 := callMCP("upload_blob", map[string]any{
		"upload_id":    uid,
		"chunk_base64": base64.StdEncoding.EncodeToString(pngBytes[mid:]),
		"chunk_index":  1,
		"final":        true,
	})
	if c1["sha256"] != putBlob.SHA256 || c1["url"] != "/api/v1/blobs/"+putBlob.SHA256 {
		t.Fatalf("chunked upload sha mismatch: got %+v want %s", c1, putBlob.SHA256)
	}

	// 4. Direct URL mode on upload_blob
	remoteImg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer remoteImg.Close()
	urlRes := callMCP("upload_blob", map[string]any{"url": remoteImg.URL + "/pic.png"})
	if urlRes["sha256"] != putBlob.SHA256 {
		t.Fatalf("upload_blob(url) sha mismatch: got %+v want %s", urlRes, putBlob.SHA256)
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
