package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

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

func runCommentCLI(t *testing.T, extraFlags []string, args ...string) string {
	t.Helper()
	var out, errBuf bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errBuf,
		StdinIsTTY: true,
	}
	full := append([]string{}, extraFlags...)
	full = append(full, args...)
	if err := runner.Run(context.Background(), full); err != nil {
		t.Fatalf("mote %v failed: %v (stderr=%s)", full, err, errBuf.String())
	}
	return out.String()
}

func TestCLICommentsDirectAndLiveHTTPWithSSE(t *testing.T) {
	// --- Part 1: Direct mode (--direct --data <dir>) ---
	dataDir := t.TempDir()
	directFlags := []string{"--direct", "--data", dataDir}

	noteRaw := runCommentCLI(t, directFlags, "add", "Alpha beta gamma delta.", "--title", "Spec Doc", "--json")
	var createdNote noteops.NoteDetail
	if err := json.Unmarshal([]byte(noteRaw), &createdNote); err != nil {
		t.Fatalf("unmarshal note: %v", err)
	}

	// Add inline comment via --quote
	addInlineRaw := runCommentCLI(t, directFlags, "comment", "add", "Spec Doc", "Check beta gamma phrasing", "--quote", "beta gamma", "--author", "Shaw", "--json")
	var inlineTh model.CommentThread
	if err := json.Unmarshal([]byte(addInlineRaw), &inlineTh); err != nil {
		t.Fatalf("unmarshal inline comment: %v", err)
	}
	if inlineTh.Scope != "inline" || inlineTh.QuoteText != "beta gamma" {
		t.Fatalf("unexpected inline thread: %+v", inlineTh)
	}

	// Verify note content_json was anchored in direct mode
	showNoteRaw := runCommentCLI(t, directFlags, "show", createdNote.ID[:8], "--json")
	if !strings.Contains(showNoteRaw, inlineTh.ID) {
		t.Fatalf("expected comment mark threadId %s in note JSON: %s", inlineTh.ID, showNoteRaw)
	}

	// Reply, Edit, Show, Resolve, Reopen, Delete in direct mode (using ShortID)
	replyRaw := runCommentCLI(t, directFlags, "comment", "reply", inlineTh.ShortID, "Looks good now", "--author", "Reviewer", "--json")
	var repliedTh model.CommentThread
	_ = json.Unmarshal([]byte(replyRaw), &repliedTh)
	if len(repliedTh.Messages) != 2 {
		t.Fatalf("expected 2 messages after reply, got %d", len(repliedTh.Messages))
	}

	replyMsgShort := repliedTh.Messages[1].ShortID
	editRaw := runCommentCLI(t, directFlags, "comment", "edit", replyMsgShort, "Approved!", "--json")
	if !strings.Contains(editRaw, "Approved!") {
		t.Fatalf("expected edited message text in %s", editRaw)
	}

	showOut := runCommentCLI(t, directFlags, "comment", "show", inlineTh.ShortID)
	if !strings.Contains(showOut, "beta gamma") || !strings.Contains(showOut, "Approved!") {
		t.Fatalf("unexpected comment show output: %s", showOut)
	}

	runCommentCLI(t, directFlags, "comment", "resolve", inlineTh.ShortID)
	openOut := runCommentCLI(t, directFlags, "comment", "ls", createdNote.ID[:8], "--status", "open", "--json")
	if strings.Contains(openOut, inlineTh.ID) {
		t.Fatalf("resolved thread should not appear in --status open: %s", openOut)
	}
	resOut := runCommentCLI(t, directFlags, "comment", "ls", createdNote.ID[:8], "--status", "resolved", "--json")
	if !strings.Contains(resOut, inlineTh.ID) {
		t.Fatalf("resolved thread should appear in --status resolved: %s", resOut)
	}

	runCommentCLI(t, directFlags, "comment", "reopen", inlineTh.ShortID)
	reopenCheck := runCommentCLI(t, directFlags, "comment", "ls", createdNote.ID[:8], "--status", "open", "--json")
	if !strings.Contains(reopenCheck, inlineTh.ID) {
		t.Fatalf("reopened thread should appear in --status open: %s", reopenCheck)
	}

	runCommentCLI(t, directFlags, "comment", "rm", inlineTh.ShortID)
	afterRm := runCommentCLI(t, directFlags, "comment", "ls", createdNote.ID[:8], "--status", "all", "--json")
	if strings.Contains(afterRm, inlineTh.ID) {
		t.Fatalf("deleted thread should not appear in ls: %s", afterRm)
	}

	// --- Part 2: Live HTTP Server + Broker SSE verification ---
	srvDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = srvDir
	_ = cfg.Finalize()

	store, err := sqlite.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	localAssets, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	evCh, unsub := broker.Subscribe()
	defer unsub()

	ops := noteops.NewService(store, broker)
	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blob.NewService(store, localAssets, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		NoteOps:     ops,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "test",
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	httpFlags := []string{"--server", ts.URL}
	liveNoteRaw := runCommentCLI(t, httpFlags, "add", "Live HTTP paragraph text.", "--title", "Live Note", "--json")
	var liveNote noteops.NoteDetail
	_ = json.Unmarshal([]byte(liveNoteRaw), &liveNote)

	// Drain initial note creation events
	for len(evCh) > 0 {
		<-evCh
	}

	liveCommentRaw := runCommentCLI(t, httpFlags, "comment", "add", liveNote.ID[:8], "Live inline thread", "--quote", "HTTP paragraph", "--json")
	var liveThread model.CommentThread
	if err := json.Unmarshal([]byte(liveCommentRaw), &liveThread); err != nil {
		t.Fatalf("unmarshal live thread: %v", err)
	}

	sawCommentEvent := false
	sawNoteEvent := false
	for len(evCh) > 0 {
		ev := <-evCh
		if ev.Entity == "comment" && ev.ID == liveNote.ID {
			sawCommentEvent = true
		}
		if ev.Entity == "note" && ev.ID == liveNote.ID {
			sawNoteEvent = true
		}
	}
	if !sawCommentEvent || !sawNoteEvent {
		t.Fatalf("expected both comment and note SSE events over live HTTP, got comment=%v note=%v", sawCommentEvent, sawNoteEvent)
	}
}
