package server_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/gc"
	"github.com/Lynrando/Mote/internal/service/hub"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type testEnv struct {
	srv     *server.Server
	store   *db.SQLStore
	syncSvc *syncsvc.Service
	crdtSvc *crdt.Service
	blobSvc *blob.Service
	gcRun   *gc.Runner
}

func setupTestEnv(t *testing.T, addr string, corsOrigins []string, distFS fstest.MapFS) *testEnv {
	t.Helper()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.Addr = addr
	cfg.DataDir = dataDir
	cfg.CORSOrigins = corsOrigins
	cfg.MaxBlobMB = 1
	cfg.DB.DSN = filepath.Join(dataDir, "mote.db")
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}

	store, err := sqlite.Open(context.Background(), cfg.DB.DSN)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	loc, err := local.New("local", dataDir, false)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	reg := storage.NewRegistry()
	_ = reg.Register(loc, false)
	_ = reg.SetDefault("local")

	h := hub.New()
	syncService := syncsvc.NewService(store, h, cfg.GCGraceDays)
	crdtService := crdt.NewService(store, h, cfg.GCGraceDays)
	blobService := blob.NewService(store, reg, cfg.MaxBlobBytes(), cfg.GCGraceDays, cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	gcRunner := gc.NewRunner(store, syncService, crdtService, blobService, nil)

	srv := server.New(server.Dependencies{
		Config:        cfg,
		Store:         store,
		Registry:      reg,
		Hub:           h,
		SyncService:   syncService,
		CRDTService:   crdtService,
		BlobService:   blobService,
		Authenticator: server.NoopAuthenticator{},
		DistFS:        distFS,
	})
	srv.SetSSEKeepaliveInterval(60 * time.Millisecond)

	return &testEnv{
		srv:     srv,
		store:   store,
		syncSvc: syncService,
		crdtSvc: crdtService,
		blobSvc: blobService,
		gcRun:   gcRunner,
	}
}

func doReq(h http.Handler, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:5230"+target, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// pipeResponseWriter enables hermetic, race-free streaming SSE testing without opening TCP ports.
type pipeResponseWriter struct {
	mu      sync.Mutex
	headers http.Header
	status  int
	pw      *io.PipeWriter
	ready   chan struct{}
	once    sync.Once
}

func newPipeResponseWriter() (*pipeResponseWriter, *io.PipeReader) {
	pr, pw := io.Pipe()
	return &pipeResponseWriter{
		headers: make(http.Header),
		pw:      pw,
		ready:   make(chan struct{}),
	}, pr
}

func (p *pipeResponseWriter) Header() http.Header { return p.headers }

func (p *pipeResponseWriter) WriteHeader(code int) {
	p.mu.Lock()
	p.status = code
	p.mu.Unlock()
	p.once.Do(func() { close(p.ready) })
}

func (p *pipeResponseWriter) Write(b []byte) (int, error) {
	p.once.Do(func() {
		p.mu.Lock()
		if p.status == 0 {
			p.status = http.StatusOK
		}
		p.mu.Unlock()
		close(p.ready)
	})
	return p.pw.Write(b)
}

func (p *pipeResponseWriter) Flush() {}

func TestSecurityGuardrailsCSRFHostCORSAndWarning(t *testing.T) {
	// Security warning triggers on non-loopback + auth_mode=none, silent on loopback.
	cfgLoop := config.Defaults()
	cfgLoop.Addr = "127.0.0.1:5230"
	if server.LogSecurityWarningIfNeeded(nil, cfgLoop) {
		t.Fatal("should not warn on loopback addr")
	}
	cfgOpen := config.Defaults()
	cfgOpen.Addr = "0.0.0.0:5230"
	if !server.LogSecurityWarningIfNeeded(nil, cfgOpen) {
		t.Fatal("expected [SECURITY WARNING] on 0.0.0.0 with auth_mode=none")
	}

	env := setupTestEnv(t, "127.0.0.1:5230", []string{"http://localhost:5173"}, nil)
	h := env.srv.Handler()

	// 1. DNS Rebinding guard: Host=evil.com -> 403
	reqBadHost := httptest.NewRequest(http.MethodGet, "http://evil.com/api/v1/meta", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqBadHost)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", rec.Code)
	}

	// 2. Disallowed Origin -> 403
	rec = doReq(h, http.MethodGet, "/api/v1/meta", nil, map[string]string{
		"Origin": "https://attacker.example",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed Origin, got %d", rec.Code)
	}

	// 3. Allowed Origin echoes exact origin (NEVER "*")
	rec = doReq(h, http.MethodGet, "/api/v1/meta", nil, map[string]string{
		"Origin": "http://localhost:5173",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed Origin, got %d", rec.Code)
	}
	if acao := rec.Header().Get("Access-Control-Allow-Origin"); acao != "http://localhost:5173" {
		t.Fatalf("expected exact origin echo, got %q", acao)
	}

	// 4. Write request without X-Mote-Device-Id -> 403 (CSRF protection)
	rec = doReq(h, http.MethodPost, "/api/v1/sync/push", strings.NewReader(`{"ops":[]}`), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for write without X-Mote-Device-Id, got %d", rec.Code)
	}

	// 5. Write request WITH X-Mote-Device-Id -> 200
	rec = doReq(h, http.MethodPost, "/api/v1/sync/push", strings.NewReader(`{"ops":[]}`), map[string]string{
		"X-Mote-Device-Id": "dev-01",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for write with X-Mote-Device-Id, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEndToEndHTTPMetaSyncCRDTBlobAndSSE(t *testing.T) {
	env := setupTestEnv(t, "127.0.0.1:5230", nil, nil)
	h := env.srv.Handler()
	devHeaders := map[string]string{"X-Mote-Device-Id": "dev-1"}

	// 1. /healthz and /readyz
	for _, ep := range []string{"/healthz", "/readyz"} {
		rec := doReq(h, http.MethodGet, ep, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: status=%d body=%s", ep, rec.Code, rec.Body.String())
		}
	}

	// 2. /api/v1/meta
	rec := doReq(h, http.MethodGet, "/api/v1/meta", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/meta: %d", rec.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if meta["instance_id"] == "" || meta["protocol_version"] != float64(1) || meta["auth_mode"] != "none" || meta["auth_required"] != false {
		t.Fatalf("unexpected /api/v1/meta: %+v", meta)
	}

	// 3. POST /api/v1/devices/register
	rec = doReq(h, http.MethodPost, "/api/v1/devices/register", strings.NewReader(`{"device_id":"dev-1","name":"MacBook","platform":"web"}`), devHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("register device failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Open SSE stream and verify anti-buffering headers, heartbeat, AND live push event!
	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSSE()
	pw, pr := newPipeResponseWriter()
	reqSSE := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5230/api/v1/sync/stream", nil).WithContext(sseCtx)
	reqSSE.Header.Set("X-Mote-Device-Id", "dev-2")

	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		defer pw.pw.Close()
		h.ServeHTTP(pw, reqSSE)
	}()

	// Wait until SSE headers are written and subscribed.
	<-pw.ready
	if pw.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("expected X-Accel-Buffering: no, got %q", pw.Header().Get("X-Accel-Buffering"))
	}
	if pw.Header().Get("Cache-Control") != "no-cache, no-transform" {
		t.Fatalf("expected Cache-Control: no-cache, no-transform, got %q", pw.Header().Get("Cache-Control"))
	}

	// Trigger a note push from dev-1 while dev-2 listens on SSE.
	t0 := time.UnixMilli(1_764_201_600_000)
	env.syncSvc.SetNowFunc(func() time.Time { return t0 })
	env.crdtSvc.SetNowFunc(func() time.Time { return t0 })
	notePayload := `{"ops":[{"op_id":"op-e2e-1","entity_type":"note_meta","entity_id":"note-e2e","hlc":"1764201600001-0000-dev10000","payload":{"id":"note-e2e","title":"Hello SSE","title_hlc":"1764201600001-0000-dev10000","updated_hlc":"1764201600001-0000-dev10000","pinned":true,"pinned_hlc":"1764201600001-0000-dev10000"}}]}`
	recPush := doReq(h, http.MethodPost, "/api/v1/sync/push", strings.NewReader(notePayload), devHeaders)
	if recPush.Code != http.StatusOK {
		t.Fatalf("POST /sync/push failed: %d %s", recPush.Code, recPush.Body.String())
	}

	scanner := bufio.NewScanner(pr)
	sawKeepalive := false
	sawPushEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == ": keepalive" {
			sawKeepalive = true
		}
		if strings.HasPrefix(line, "data: ") {
			var ev model.SSEEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil {
				if ev.EntityID == "note-e2e" && ev.OriginDeviceID == "dev-1" && ev.EntityType == "note_meta" {
					sawPushEvent = true
				}
			}
		}
		if sawKeepalive && sawPushEvent {
			break
		}
	}
	cancelSSE()
	_ = pr.Close()
	<-sseDone
	if !sawKeepalive || !sawPushEvent {
		t.Fatalf("SSE missing frames: keepalive=%v pushEvent=%v", sawKeepalive, sawPushEvent)
	}

	// 5. Bootstrap & Pull + 410 Gone over HTTP
	recBoot := doReq(h, http.MethodGet, "/api/v1/sync/bootstrap?stage=notes", nil, nil)
	if recBoot.Code != http.StatusOK || !strings.Contains(recBoot.Body.String(), "Hello SSE") {
		t.Fatalf("GET /sync/bootstrap?stage=notes failed: %d %s", recBoot.Code, recBoot.Body.String())
	}
	recPull := doReq(h, http.MethodGet, "/api/v1/sync/pull?since=0", nil, nil)
	if recPull.Code != http.StatusOK || !strings.Contains(recPull.Body.String(), "note-e2e") {
		t.Fatalf("GET /sync/pull failed: %d %s", recPull.Code, recPull.Body.String())
	}

	// 6. CRDT updates, state, and snapshot + 409 conflict over HTTP
	crdtReqBody := `{"op_id":"op-crdt-e2e","update_b64":"` + base64.StdEncoding.EncodeToString([]byte("yjs-bin")) + `"}`
	recCRDT := doReq(h, http.MethodPost, "/api/v1/notes/note-e2e/crdt/updates", strings.NewReader(crdtReqBody), devHeaders)
	if recCRDT.Code != http.StatusOK {
		t.Fatalf("POST crdt/updates failed: %d %s", recCRDT.Code, recCRDT.Body.String())
	}
	var updResp crdt.AppendUpdateResponse
	_ = json.Unmarshal(recCRDT.Body.Bytes(), &updResp)

	recState := doReq(h, http.MethodGet, "/api/v1/notes/note-e2e/crdt/state?after_seq=0", nil, nil)
	if recState.Code != http.StatusOK {
		t.Fatalf("GET crdt/state failed: %d", recState.Code)
	}
	var st crdt.StateResponse
	_ = json.Unmarshal(recState.Body.Bytes(), &st)
	if len(st.Updates) != 1 || st.LatestCRDTSeq != updResp.CRDTSeq {
		t.Fatalf("unexpected crdt/state: %+v", st)
	}

	snapRaw := []byte("full-yjs-snapshot")
	snapSum := sha256.Sum256(snapRaw)
	snapPayload, _ := json.Marshal(crdt.SaveSnapshotRequest{
		CoversSeq:      updResp.CRDTSeq,
		PrevCoversSeq:  0,
		SnapshotB64:    base64.StdEncoding.EncodeToString(snapRaw),
		StateVectorB64: base64.StdEncoding.EncodeToString([]byte("sv")),
		SnapshotSHA256: hex.EncodeToString(snapSum[:]),
	})
	recSnap := doReq(h, http.MethodPost, "/api/v1/notes/note-e2e/crdt/snapshot", bytes.NewReader(snapPayload), devHeaders)
	if recSnap.Code != http.StatusOK {
		t.Fatalf("POST crdt/snapshot failed: %d %s", recSnap.Code, recSnap.Body.String())
	}
	// Stale prev_covers_seq -> 409 Conflict
	recSnapConflict := doReq(h, http.MethodPost, "/api/v1/notes/note-e2e/crdt/snapshot", bytes.NewReader(snapPayload), devHeaders)
	if recSnapConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 on stale snapshot, got %d %s", recSnapConflict.Code, recSnapConflict.Body.String())
	}

	// Prune events (>60d) and verify HTTP 410 Gone on stale pull cursor
	env.gcRun.SetNowFunc(func() time.Time { return t0.Add(65 * 24 * time.Hour) })
	_, _ = env.gcRun.RunOnce(context.Background())
	rec410 := doReq(h, http.MethodGet, "/api/v1/sync/pull?since=1", nil, nil)
	if rec410.Code != http.StatusGone || !strings.Contains(rec410.Body.String(), "cursor_expired") {
		t.Fatalf("expected 410 cursor_expired, got %d %s", rec410.Code, rec410.Body.String())
	}

	// 7. Blob PUT (valid + bad hash 400 + oversize 413) + Exists + Range GET (206) + ETag (304) + ?thumb=w400
	img := image.NewRGBA(image.Rect(0, 0, 600, 300))
	img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	rawImg := pngBuf.Bytes()
	sum := sha256.Sum256(rawImg)
	sha := hex.EncodeToString(sum[:])

	// Bad hash -> 400
	wrongSHA := strings.Repeat("a", 64)
	recBadBlob := doReq(h, http.MethodPut, "/api/v1/blobs/"+wrongSHA, bytes.NewReader(rawImg), map[string]string{
		"X-Mote-Device-Id": "dev-1",
		"Content-Type":     "image/png",
	})
	if recBadBlob.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for sha256 mismatch, got %d", recBadBlob.Code)
	}

	// Oversize (>1MB configured in setupTestEnv) -> 413
	huge := bytes.Repeat([]byte("z"), 1024*1024+16)
	hugeSum := sha256.Sum256(huge)
	recBig := doReq(h, http.MethodPut, "/api/v1/blobs/"+hex.EncodeToString(hugeSum[:]), bytes.NewReader(huge), map[string]string{
		"X-Mote-Device-Id": "dev-1",
	})
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversize blob, got %d %s", recBig.Code, recBig.Body.String())
	}

	// Valid PUT -> 200
	recPut := doReq(h, http.MethodPut, "/api/v1/blobs/"+sha+"?width=600&height=300", bytes.NewReader(rawImg), map[string]string{
		"X-Mote-Device-Id": "dev-1",
		"Content-Type":     "image/png",
	})
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT blob failed: %d %s", recPut.Code, recPut.Body.String())
	}

	// POST /api/v1/blobs/exists
	recExists := doReq(h, http.MethodPost, "/api/v1/blobs/exists", strings.NewReader(`{"hashes":["`+sha+`","`+wrongSHA+`"]}`), devHeaders)
	if recExists.Code != http.StatusOK || !strings.Contains(recExists.Body.String(), sha) {
		t.Fatalf("POST blobs/exists failed: %d %s", recExists.Code, recExists.Body.String())
	}

	// Range request -> 206 Partial Content
	recRange := doReq(h, http.MethodGet, "/api/v1/blobs/"+sha, nil, map[string]string{"Range": "bytes=0-15"})
	if recRange.Code != http.StatusPartialContent || !bytes.Equal(recRange.Body.Bytes(), rawImg[:16]) {
		t.Fatalf("GET Range blob failed: status=%d len=%d", recRange.Code, recRange.Body.Len())
	}

	// If-None-Match -> 304 Not Modified
	rec304 := doReq(h, http.MethodGet, "/api/v1/blobs/"+sha, nil, map[string]string{"If-None-Match": `"` + sha + `"`})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}

	// Thumbnail ?thumb=w400 -> 200 immutable JPEG
	recThumb := doReq(h, http.MethodGet, "/api/v1/blobs/"+sha+"?thumb=w400", nil, nil)
	if recThumb.Code != http.StatusOK || !strings.Contains(recThumb.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET thumb=w400 failed: status=%d cc=%q", recThumb.Code, recThumb.Header().Get("Cache-Control"))
	}
}

func TestSPAHandlerPlaceholderAndBuiltAssets(t *testing.T) {
	// 1. Placeholder mode (no index.html yet)
	envEmpty := setupTestEnv(t, "127.0.0.1:5230", nil, fstest.MapFS{})
	rec := doReq(envEmpty.srv.Handler(), http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Mote Backend is Running") {
		t.Fatalf("expected placeholder HTML, got %d %s", rec.Code, rec.Body.String())
	}

	// Unknown /api/* must return 404 JSON, never HTML!
	recAPI := doReq(envEmpty.srv.Handler(), http.MethodGet, "/api/v1/does-not-exist", nil, nil)
	if recAPI.Code != http.StatusNotFound || !strings.Contains(recAPI.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected 404 JSON for unknown /api route, got %d %q", recAPI.Code, recAPI.Header().Get("Content-Type"))
	}

	// 2. Built dist mode: /assets/* immutable, SPA routes fallback to index.html with no-cache.
	builtFS := fstest.MapFS{
		"index.html":           &fstest.MapFile{Data: []byte("<html><body>Mote SPA</body></html>")},
		"assets/app-abc123.js": &fstest.MapFile{Data: []byte("console.log('mote');")},
	}
	envBuilt := setupTestEnv(t, "127.0.0.1:5230", nil, builtFS)

	recAsset := doReq(envBuilt.srv.Handler(), http.MethodGet, "/assets/app-abc123.js", nil, nil)
	if recAsset.Code != http.StatusOK || recAsset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected /assets response: code=%d cc=%q", recAsset.Code, recAsset.Header().Get("Cache-Control"))
	}

	recSPA := doReq(envBuilt.srv.Handler(), http.MethodGet, "/notes/some-uuid", nil, nil)
	if recSPA.Code != http.StatusOK || recSPA.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(recSPA.Body.String(), "Mote SPA") {
		t.Fatalf("unexpected SPA fallback: code=%d cc=%q body=%q", recSPA.Code, recSPA.Header().Get("Cache-Control"), recSPA.Body.String())
	}
}
