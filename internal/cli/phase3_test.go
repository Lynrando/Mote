package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func TestPhase3CLISubcommandsRegistered(t *testing.T) {
	for _, sub := range []string{"link-mention", "watch", "export-note", "open"} {
		if !cli.IsCLISubcommand(sub) {
			t.Errorf("cli.IsCLISubcommand(%q) = false, want true", sub)
		}
	}
}

func TestPhase3CLIHybridUnlinkedExportWatchAndOpen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	runDirect := func(args ...string) (string, error) {
		var out, errOut bytes.Buffer
		r := &cli.Runner{
			In:         strings.NewReader(""),
			Out:        &out,
			ErrOut:     &errOut,
			StdinIsTTY: true,
		}
		fullArgs := append([]string{"--data", dataDir, "--direct"}, args...)
		err := r.Run(ctx, fullArgs)
		return out.String(), err
	}

	// 1. Seed notes in direct mode.
	outTarget, err := runDirect("add", "--title", "Graph Engine", "Encrypted cloud sync architecture and local graph indexing.", "--json")
	if err != nil {
		t.Fatalf("add target: %v", err)
	}
	var targetNote noteops.NoteDetail
	_ = json.Unmarshal([]byte(outTarget), &targetNote)

	outSrc, err := runDirect("add", "--title", "Release Notes", "Shipped Graph Engine in pure Go today.", "--json")
	if err != nil {
		t.Fatalf("add source: %v", err)
	}
	var srcNote noteops.NoteDetail
	_ = json.Unmarshal([]byte(outSrc), &srcNote)

	if _, err := runDirect("add", "--title", "Hidden Secret", "Encrypted cloud sync architecture secret.", "--hidden"); err != nil {
		t.Fatalf("add hidden: %v", err)
	}

	// 2. mote search --hybrid --exclude-hidden --json
	hybOut, err := runDirect("search", "encrypted cloud sync architecture overview", "--hybrid", "--exclude-hidden", "--json")
	if err != nil {
		t.Fatalf("search --hybrid: %v", err)
	}
	var hybRes noteops.NoteListResult
	if err := json.Unmarshal([]byte(hybOut), &hybRes); err != nil {
		t.Fatalf("decode hybrid search JSON: %v", err)
	}
	if len(hybRes.Notes) == 0 || hybRes.Notes[0].ID != targetNote.ID {
		t.Fatalf("expected targetNote first in CLI --hybrid search, got %+v", hybRes.Notes)
	}
	for _, n := range hybRes.Notes {
		if n.EffectiveHidden {
			t.Fatalf("hidden note leaked in CLI --hybrid --exclude-hidden: %+v", n)
		}
	}

	// 3. mote backlinks <ref> --unlinked --json & mote link-mention <src> <dst> --json
	umOut, err := runDirect("backlinks", targetNote.ID, "--unlinked", "--json")
	if err != nil {
		t.Fatalf("backlinks --unlinked: %v", err)
	}
	var umRes noteops.UnlinkedMentionsResult
	if err := json.Unmarshal([]byte(umOut), &umRes); err != nil {
		t.Fatalf("decode unlinked mentions: %v", err)
	}
	if len(umRes.UnlinkedMentions) != 1 || umRes.UnlinkedMentions[0].SourceNoteID != srcNote.ID {
		t.Fatalf("expected 1 unlinked mention from srcNote, got %+v", umRes)
	}

	lmOut, err := runDirect("link-mention", srcNote.ID, targetNote.ID, "--json")
	if err != nil {
		t.Fatalf("link-mention: %v", err)
	}
	var lmRes noteops.LinkMentionResult
	if err := json.Unmarshal([]byte(lmOut), &lmRes); err != nil || lmRes.LinkedCount != 1 {
		t.Fatalf("expected LinkedCount=1, got %+v (err=%v)", lmRes, err)
	}

	// 4. mote export-note (HTML & PDF)
	htmlPath := filepath.Join(t.TempDir(), "release.html")
	if _, err := runDirect("export-note", srcNote.ID, "--out", htmlPath, "--theme", "auto", "--json"); err != nil {
		t.Fatalf("export-note html: %v", err)
	}
	htmlBytes, err := os.ReadFile(htmlPath)
	if err != nil || !strings.Contains(string(htmlBytes), "[[Graph Engine]]") {
		t.Fatalf("expected exported HTML containing [[Graph Engine]], err=%v", err)
	}

	pdfPath := filepath.Join(t.TempDir(), "release.pdf")
	if _, err := runDirect("export-note", srcNote.ID, "--out", pdfPath, "--format", "pdf", "--theme", "light", "--json"); err != nil {
		t.Fatalf("export-note pdf: %v", err)
	}
	pdfBytes, err := os.ReadFile(pdfPath)
	if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) {
		t.Fatalf("expected exported PDF starting with %%PDF-1.4, err=%v", err)
	}

	// 5. mote watch in offline/direct SQLite polling mode (--direct --max-events 1 & --timeout)
	var watchDirectBuf bytes.Buffer
	watchRunner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &watchDirectBuf,
		ErrOut:     &bytes.Buffer{},
		StdinIsTTY: true,
	}
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watchRunner.Run(ctx, []string{
			"--data", dataDir, "--direct",
			"watch", "--events", "note", "--max-events", "1", "--timeout", "4s",
		})
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := runDirect("append", targetNote.ID, "Added paragraph while watching offline SQLite."); err != nil {
		t.Fatalf("append during offline watch: %v", err)
	}
	if err := <-watchDone; err != nil {
		t.Fatalf("offline mote watch returned error: %v", err)
	}
	var offlineEv model.ChangeEvent
	if err := json.Unmarshal(bytes.TrimSpace(watchDirectBuf.Bytes()), &offlineEv); err != nil {
		t.Fatalf("decode offline watch NDJSON %q: %v", watchDirectBuf.String(), err)
	}
	if offlineEv.Entity != "note" || offlineEv.ID != targetNote.ID {
		t.Fatalf("expected offline watch note event for %s, got %+v", targetNote.ID, offlineEv)
	}

	// Verify --timeout expires cleanly with exit 0 (nil error) when no events occur.
	if err := watchRunner.Run(ctx, []string{"--data", dataDir, "--direct", "watch", "--timeout", "120ms"}); err != nil {
		t.Fatalf("expected clean nil exit on watch --timeout, got %v", err)
	}

	// 6. Spin up live HTTP server to test live SSE `mote watch` and `mote open` desktop IPC!
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	_ = cfg.Finalize()
	st, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open live: %v", err)
	}
	defer st.Close()
	ls, _ := local.New(dataDir)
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
	defer ts.Close()

	// Live SSE mote watch (--server ts.URL --events comment --note targetNote.ShortID --max-events 1)
	var liveWatchBuf bytes.Buffer
	liveWatchRunner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &liveWatchBuf,
		ErrOut:     &bytes.Buffer{},
		StdinIsTTY: true,
	}
	liveWatchDone := make(chan error, 1)
	go func() {
		liveWatchDone <- liveWatchRunner.Run(ctx, []string{
			"--server", ts.URL,
			"watch", "--events", "comment", "--note", targetNote.ID, "--max-events", "1", "--timeout", "4s",
		})
	}()
	time.Sleep(120 * time.Millisecond)
	broker.Publish(model.ChangeEvent{Entity: "note", ID: srcNote.ID, Action: "upsert"})
	broker.Publish(model.ChangeEvent{Entity: "comment", ID: targetNote.ID, Action: "upsert"})
	if err := <-liveWatchDone; err != nil {
		t.Fatalf("live SSE mote watch failed: %v", err)
	}
	var liveEv model.ChangeEvent
	if err := json.Unmarshal(bytes.TrimSpace(liveWatchBuf.Bytes()), &liveEv); err != nil || liveEv.Entity != "comment" || liveEv.ID != targetNote.ID {
		t.Fatalf("unexpected live SSE watch output %q (err=%v)", liveWatchBuf.String(), err)
	}

	// mote open against headless server (returns structured desktop_unavailable status without error)
	var headlessOpenBuf bytes.Buffer
	openRunner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &headlessOpenBuf,
		ErrOut:     &bytes.Buffer{},
		StdinIsTTY: true,
	}
	if err := openRunner.Run(ctx, []string{"--server", ts.URL, "open", targetNote.ID, "--split", "--json"}); err != nil {
		t.Fatalf("mote open headless: %v", err)
	}
	var headlessRes cli.OpenDesktopURLResult
	_ = json.Unmarshal(headlessOpenBuf.Bytes(), &headlessRes)
	if headlessRes.Opened || headlessRes.Status != "desktop_unavailable" {
		t.Fatalf("expected desktop_unavailable on headless server, got %+v", headlessRes)
	}

	// Attach desktop handler -> mote open dispatches via POST /api/v1/desktop/open-url!
	var (
		openMu    sync.Mutex
		openedURL string
	)
	srv.SetDesktopOpenURLHandler(func(rawURL string) error {
		openMu.Lock()
		openedURL = rawURL
		openMu.Unlock()
		return nil
	})
	var attachedOpenBuf bytes.Buffer
	openRunner.Out = &attachedOpenBuf
	if err := openRunner.Run(ctx, []string{"--server", ts.URL, "open", targetNote.ID, "--split", "--json"}); err != nil {
		t.Fatalf("mote open attached: %v", err)
	}
	var attachedRes cli.OpenDesktopURLResult
	_ = json.Unmarshal(attachedOpenBuf.Bytes(), &attachedRes)
	wantDeepLink := "mote://note/" + targetNote.ID + "?split=1"
	openMu.Lock()
	gotOpened := openedURL
	openMu.Unlock()
	if !attachedRes.Opened || attachedRes.URL != wantDeepLink || gotOpened != wantDeepLink {
		t.Fatalf("expected opened deep link %q, got res=%+v callback=%q", wantDeepLink, attachedRes, gotOpened)
	}
}
