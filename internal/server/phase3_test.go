package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func newPhase3TestServer(t *testing.T) (*server.Server, *noteops.Service, *events.Broker, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	tmpDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = tmpDir
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}
	st, err := sqlite.Open(ctx, filepath.Join(tmpDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ls, err := local.New(tmpDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(st, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(st, broker)

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       st,
		Broker:      broker,
		BlobService: blobSvc,
		NoteOps:     ops,
		Version:     "test",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ops, broker, ts
}

func TestPhase3ServerHybridSearchUnlinkedExportAndDesktopOpenURL(t *testing.T) {
	srv, ops, broker, ts := newPhase3TestServer(t)
	ctx := context.Background()

	target, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Rust Engine",
		Content: "Core encrypted cloud sync architecture notes.",
		Tags:    []string{"systems"},
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	source, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Migration Log",
		Content: "We benchmarked Rust Engine against pure Go.",
	})
	if err != nil {
		t.Fatalf("CreateNote source: %v", err)
	}
	_, err = ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Hidden Sync Secret",
		Content: "Encrypted cloud sync architecture secret token.",
		Hidden:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote hidden: %v", err)
	}

	// 1. GET /api/v1/notes/search?mode=hybrid&hidden=exclude
	resp, err := http.Get(ts.URL + "/api/v1/notes/search?q=encrypted+cloud+sync+architecture+guide&mode=hybrid&hidden=exclude")
	if err != nil {
		t.Fatalf("GET /api/v1/notes/search: %v", err)
	}
	var searchRes noteops.NoteListResult
	_ = json.NewDecoder(resp.Body).Decode(&searchRes)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(searchRes.Notes) == 0 || searchRes.Notes[0].ID != target.ID {
		t.Fatalf("expected target note first in hybrid search (excluding hidden), status=%d res=%+v", resp.StatusCode, searchRes)
	}
	for _, n := range searchRes.Notes {
		if n.EffectiveHidden {
			t.Fatalf("hidden note leaked in hybrid search: %+v", n)
		}
	}

	// 2. GET /api/v1/notes/{id}/unlinked-mentions & POST /api/v1/notes/{id}/link-mention
	umResp, err := http.Get(ts.URL + "/api/v1/notes/" + target.ID + "/unlinked-mentions")
	if err != nil {
		t.Fatalf("GET unlinked-mentions: %v", err)
	}
	var umPayload noteops.UnlinkedMentionsResult
	_ = json.NewDecoder(umResp.Body).Decode(&umPayload)
	_ = umResp.Body.Close()
	if umResp.StatusCode != http.StatusOK || len(umPayload.UnlinkedMentions) != 1 || umPayload.UnlinkedMentions[0].SourceNoteID != source.ID {
		t.Fatalf("expected 1 unlinked mention from source, status=%d got=%+v", umResp.StatusCode, umPayload)
	}

	linkBody, _ := json.Marshal(map[string]string{"target_note_id": target.ID})
	linkResp, err := http.Post(ts.URL+"/api/v1/notes/"+source.ID+"/link-mention", "application/json", bytes.NewReader(linkBody))
	if err != nil {
		t.Fatalf("POST link-mention: %v", err)
	}
	var linkPayload noteops.LinkMentionResult
	_ = json.NewDecoder(linkResp.Body).Decode(&linkPayload)
	_ = linkResp.Body.Close()
	if linkResp.StatusCode != http.StatusOK || linkPayload.LinkedCount != 1 {
		t.Fatalf("expected LinkedCount=1, status=%d payload=%+v", linkResp.StatusCode, linkPayload)
	}

	// 3. GET /api/v1/notes/{id}/export?format=html & format=pdf
	htmlResp, err := http.Get(ts.URL + "/api/v1/notes/" + source.ID + "/export?format=html&theme=auto")
	if err != nil {
		t.Fatalf("GET export html: %v", err)
	}
	htmlData, _ := io.ReadAll(htmlResp.Body)
	_ = htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK || !strings.Contains(string(htmlData), "[[Rust Engine]]") {
		t.Fatalf("expected HTML export containing linked [[Rust Engine]], status=%d", htmlResp.StatusCode)
	}

	pdfResp, err := http.Get(ts.URL + "/api/v1/notes/" + source.ID + "/export?format=pdf&theme=dark")
	if err != nil {
		t.Fatalf("GET export pdf: %v", err)
	}
	pdfData, _ := io.ReadAll(pdfResp.Body)
	_ = pdfResp.Body.Close()
	if pdfResp.StatusCode != http.StatusOK || !bytes.HasPrefix(pdfData, []byte("%PDF-1.4\n")) {
		t.Fatalf("expected valid %%PDF-1.4 export, status=%d len=%d", pdfResp.StatusCode, len(pdfData))
	}

	// 4. POST /api/v1/desktop/open-url -> 503 when headless, 400 on bad URL, 200 when desktop handler attached!
	openBody, _ := json.Marshal(map[string]string{"url": "mote://note/" + target.ID + "?split=1"})
	headlessResp, err := http.Post(ts.URL+"/api/v1/desktop/open-url", "application/json", bytes.NewReader(openBody))
	if err != nil {
		t.Fatalf("POST open-url headless: %v", err)
	}
	_ = headlessResp.Body.Close()
	if headlessResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when headless, got %d", headlessResp.StatusCode)
	}

	badBody, _ := json.Marshal(map[string]string{"url": "https://not-mote.example"})
	badResp, err := http.Post(ts.URL+"/api/v1/desktop/open-url", "application/json", bytes.NewReader(badBody))
	if err != nil {
		t.Fatalf("POST open-url bad: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid mote:// URL, got %d", badResp.StatusCode)
	}

	var (
		mu          sync.Mutex
		receivedURL string
	)
	srv.SetDesktopOpenURLHandler(func(rawURL string) error {
		mu.Lock()
		receivedURL = rawURL
		mu.Unlock()
		return nil
	})
	attachedResp, err := http.Post(ts.URL+"/api/v1/desktop/open-url", "application/json", bytes.NewReader(openBody))
	if err != nil {
		t.Fatalf("POST open-url attached: %v", err)
	}
	_ = attachedResp.Body.Close()
	mu.Lock()
	gotURL := receivedURL
	mu.Unlock()
	if attachedResp.StatusCode != http.StatusOK || gotURL != "mote://note/"+target.ID+"?split=1" {
		t.Fatalf("expected 200 and received URL, status=%d gotURL=%q", attachedResp.StatusCode, gotURL)
	}

	// 5. Filtered SSE stream: GET /api/v1/events?events=comment&note_id=<target.ID>
	sseCtx, sseCancel := context.WithTimeout(ctx, 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events?events=comment&note_id="+target.ID, nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET filtered /api/v1/events: %v", err)
	}
	defer sseResp.Body.Close()

	reader := bufio.NewReader(sseResp.Body)
	// Read initial ": connected" line so subscription is active before publishing.
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("read SSE connected banner: %v", err)
	}

	// Non-matching events must be filtered out; matching comment on target.ID must arrive!
	broker.Publish(model.ChangeEvent{Entity: "note", ID: source.ID, Action: "upsert"})
	broker.Publish(model.ChangeEvent{Entity: "comment", ID: source.ID, Action: "upsert"})
	broker.Publish(model.ChangeEvent{Entity: "comment", ID: target.ID, Action: "upsert"})

	var gotEvent model.ChangeEvent
	for {
		line, rErr := reader.ReadString('\n')
		if rErr != nil {
			t.Fatalf("read filtered SSE event: %v", rErr)
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			_ = json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))), &gotEvent)
			break
		}
	}
	if gotEvent.Entity != "comment" || gotEvent.ID != target.ID {
		t.Fatalf("expected filtered comment event for %s, got %+v", target.ID, gotEvent)
	}
}
