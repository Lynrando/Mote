package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func TestCLIBlocksHistoryFolderAndTemplateHTTPAndDirect(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	_ = cfg.Finalize()

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	ops := noteops.NewService(store, broker)
	ops.SetRevisionInterval(0)

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		NoteOps:     ops,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-cli-blocks-test",
	})
	ts := httptest.NewServer(srv.Handler())

	runner := &cli.Runner{HTTPClient: ts.Client()}
	expectSSE := func(entity string) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case evt := <-sseCh:
				if evt.Entity == entity {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE entity=%s", entity)
			}
		}
	}

	// --- Phase 1: Live HTTP + SSE Mode ---

	// 1. Folder create, mv, rm, restore
	execCLI(t, runner, "--server", ts.URL, "folder", "create", "Engineering")
	expectSSE("folder")
	execCLI(t, runner, "--server", ts.URL, "folder", "create", "Specs")
	expectSSE("folder")

	mvOut := execCLI(t, runner, "--server", ts.URL, "folder", "mv", "Specs", "--parent", "Engineering", "--json")
	expectSSE("folder")
	if !strings.Contains(mvOut, `"path": "Engineering/Specs"`) {
		t.Fatalf("expected moved folder path Engineering/Specs, got:\n%s", mvOut)
	}

	execCLI(t, runner, "--server", ts.URL, "folder", "rm", "Engineering/Specs")
	expectSSE("folder")
	resFolderOut := execCLI(t, runner, "--server", ts.URL, "folder", "restore", "Engineering/Specs", "--json")
	expectSSE("folder")
	if !strings.Contains(resFolderOut, `"path": "Engineering/Specs"`) || strings.Contains(resFolderOut, `"deleted_at": 1`) {
		t.Fatalf("expected restored folder Engineering/Specs, got:\n%s", resFolderOut)
	}

	// Move back to root
	rootFolderOut := execCLI(t, runner, "--server", ts.URL, "folder", "mv", "Engineering/Specs", "--root", "--json")
	expectSSE("folder")
	if !strings.Contains(rootFolderOut, `"path": "Specs"`) {
		t.Fatalf("expected root folder path Specs, got:\n%s", rootFolderOut)
	}

	// 2. Template create, show, update, use, rm
	tplFile := filepath.Join(t.TempDir(), "rfc.md")
	_ = os.WriteFile(tplFile, []byte("## Context\n\n> [!INFO] ℹ️\n> Drafted on {{date}}\n"), 0o644)

	tplCreateOut := execCLI(t, runner, "--server", ts.URL, "template", "create", "RFC Spec",
		"--file", tplFile, "--scope", "note", "--icon", "📐", "--desc", "Architecture RFC", "--title-pattern", "RFC: {{date}}", "--tag", "rfc", "--json")
	expectSSE("template")
	var createdTpl noteops.TemplateDetail
	if err := json.Unmarshal([]byte(tplCreateOut), &createdTpl); err != nil || createdTpl.ID == "" {
		t.Fatalf("decode created template: %v raw=%s", err, tplCreateOut)
	}

	tplShowOut := execCLI(t, runner, "--server", ts.URL, "template", "show", "RFC Spec")
	if !strings.Contains(tplShowOut, "Architecture RFC") || !strings.Contains(tplShowOut, "[!INFO]") {
		t.Fatalf("unexpected template show output:\n%s", tplShowOut)
	}

	execCLI(t, runner, "--server", ts.URL, "template", "update", createdTpl.ID[:18], "--desc", "Updated RFC Desc", "--title-pattern", "RFC v2: {{date}}")
	expectSSE("template")

	useOut := execCLI(t, runner, "--server", ts.URL, "template", "use", "RFC Spec", "--folder", "Specs", "--json")
	expectSSE("note")
	var note noteops.NoteDetail
	if err := json.Unmarshal([]byte(useOut), &note); err != nil || note.ID == "" {
		t.Fatalf("decode instantiated note: %v raw=%s", err, useOut)
	}
	if !strings.HasPrefix(note.Title, "RFC v2:") || note.FolderPath != "Specs" {
		t.Fatalf("unexpected instantiated note: %+v", note.NoteSummary)
	}

	// 3. Create collection & whiteboard, then exercise `mote block` commands over HTTP + SSE
	colOut := execCLI(t, runner, "--server", ts.URL, "collection", "create", "Milestones", "--json")
	var col noteops.CollectionDetail
	_ = json.Unmarshal([]byte(colOut), &col)

	wbOut := execCLI(t, runner, "--server", ts.URL, "board", "new", "Topology Canvas", "--json")
	var wb struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(wbOut), &wb)

	// Append columns, toggleHeading, math, mermaid, collection, board
	execCLI(t, runner, "--server", ts.URL, "block", "append", note.ShortID, "--cols", "2", "--ratios", "0.4,0.6")
	expectSSE("note")
	time.Sleep(2 * time.Millisecond)
	execCLI(t, runner, "--server", ts.URL, "block", "append", note.ShortID, "Rollout Plan", "--type", "toggleH2", "--open", "false")
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "append", note.ShortID, "--latex", `E = mc^2`)
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "append", note.ShortID, "--collection", col.ShortID)
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "append", note.ShortID, "--board", wb.ID[:8])
	expectSSE("note")

	// Insert inside column 0 ("2.0") and inside toggleH2 ("3")
	execCLI(t, runner, "--server", ts.URL, "block", "insert", note.ShortID, "--target", "2.0", "--pos", "inside", "Left column paragraph")
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "insert", note.ShortID, "--target", "3", "--pos", "inside", "- [ ] Ship CLI")
	expectSSE("note")

	// Update column ratios & check task item
	execCLI(t, runner, "--server", ts.URL, "block", "update", note.ShortID, "2", "--ratios", "0.3,0.7")
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "update", note.ShortID, "3.0.0", "--checked", "true", "Ship CLI & MCP")
	expectSSE("note")

	// Convert heading "0" -> toggleH1, move blockMath into column 1 ("2.1")
	execCLI(t, runner, "--server", ts.URL, "block", "convert", note.ShortID, "0", "toggleH1")
	expectSSE("note")
	execCLI(t, runner, "--server", ts.URL, "block", "move", note.ShortID, "4", "--target", "2.1", "--pos", "inside")
	expectSSE("note")

	blocksJSON := execCLI(t, runner, "--server", ts.URL, "block", "ls", note.ShortID, "--json")
	var lsRes noteops.NoteBlocksResult
	if err := json.Unmarshal([]byte(blocksJSON), &lsRes); err != nil {
		t.Fatalf("decode block ls: %v", err)
	}
	if lsRes.Blocks[0].Type != "toggleHeading" || lsRes.Blocks[2].Type != "columnList" {
		t.Fatalf("unexpected block tree: %+v", lsRes.Blocks)
	}

	// Verify lossless `mote show` output preserves rich blocks
	showOut := execCLI(t, runner, "--server", ts.URL, "show", note.ShortID)
	for _, needle := range []string{"::: columns", "::: column width=0.3", "::: column width=0.7", "E = mc^2", "Milestones", "Topology Canvas"} {
		if !strings.Contains(showOut, needle) {
			t.Fatalf("expected mote show to contain %q, got:\n%s", needle, showOut)
		}
	}

	// History ls, show, restore over HTTP
	histOut := execCLI(t, runner, "--server", ts.URL, "history", "ls", note.ShortID, "--json")
	var histPayload struct {
		Revisions []noteops.NoteRevisionSummary `json:"revisions"`
	}
	if err := json.Unmarshal([]byte(histOut), &histPayload); err != nil || len(histPayload.Revisions) == 0 {
		t.Fatalf("expected revisions from history ls, got: %s (err=%v)", histOut, err)
	}
	firstRevPrefix := histPayload.Revisions[len(histPayload.Revisions)-1].ShortID
	revShow := execCLI(t, runner, "--server", ts.URL, "history", "show", note.ShortID, firstRevPrefix)
	if !strings.Contains(revShow, "Context") {
		t.Fatalf("expected original markdown in history show, got:\n%s", revShow)
	}

	// Close HTTP server and close srv DB handle so --direct mode exercises offline SQLite WAL!
	ts.Close()

	// --- Phase 2: Offline `--direct` SQLite WAL Mode ---
	directRunner := &cli.Runner{}

	getBlkDirect := execCLI(t, directRunner, "--direct", "--data", dataDir, "block", "get", note.ShortID, "2.1.0", "--json")
	if !strings.Contains(getBlkDirect, "blockMath") {
		t.Fatalf("expected blockMath at 2.1.0 in --direct mode, got:\n%s", getBlkDirect)
	}

	// Delete a block in --direct mode
	execCLI(t, directRunner, "--direct", "--data", dataDir, "block", "rm", note.ShortID, "5")

	// Restore revision in --direct mode
	execCLI(t, directRunner, "--direct", "--data", dataDir, "history", "restore", note.ShortID, firstRevPrefix)
	afterRestoreDirect := execCLI(t, directRunner, "--direct", "--data", dataDir, "block", "ls", note.ShortID, "--json")
	var restoredBlocks noteops.NoteBlocksResult
	_ = json.Unmarshal([]byte(afterRestoreDirect), &restoredBlocks)
	if restoredBlocks.BlockCount != 2 {
		t.Fatalf("expected 2 blocks after direct history restore, got %d", restoredBlocks.BlockCount)
	}

	// Delete template in --direct mode
	execCLI(t, directRunner, "--direct", "--data", dataDir, "template", "rm", "RFC Spec")
	tplAfterRm := execCLI(t, directRunner, "--direct", "--data", dataDir, "template", "ls")
	if strings.Contains(tplAfterRm, "RFC Spec") {
		t.Fatalf("expected RFC Spec removed from template ls, got:\n%s", tplAfterRm)
	}
}

func TestCLIHTMLBlockAppendAndUpdateHTTPAndDirect(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	_ = cfg.Finalize()

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	noteSvc := noteops.NewService(store, broker)
	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		NoteOps:     noteSvc,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "test",
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	note, err := noteSvc.CreateNote(ctx, noteops.CreateNoteInput{Title: "HTML CLI Note", Content: "Hello"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	httpRunner := &cli.Runner{HTTPClient: ts.Client()}
	appOut := execCLI(t, httpRunner, "--server", ts.URL, "block", "append", note.ShortID, "--type", "html", "--content", `<div><h3>Metrics</h3><p>99.9%</p></div>`, "--json")
	var appRes noteops.NoteBlockMutationResult
	if err := json.Unmarshal([]byte(appOut), &appRes); err != nil {
		t.Fatalf("unmarshal append result: %v\n%s", err, appOut)
	}
	if appRes.Block == nil || appRes.Block.Type != "htmlBlock" {
		t.Fatalf("expected htmlBlock from HTTP CLI append, got %+v", appRes.Block)
	}

	updOut := execCLI(t, httpRunner, "--server", ts.URL, "block", "update", note.ShortID, appRes.Block.ID, "--html", `<div><h3>Metrics</h3><p>99.99%</p></div>`, "--json")
	if !strings.Contains(updOut, "99.99%") {
		t.Fatalf("expected updated html in HTTP CLI output, got:\n%s", updOut)
	}

	directRunner := &cli.Runner{}
	directOut := execCLI(t, directRunner, "--direct", "--data", dataDir, "block", "append", note.ShortID, "--html", `<section><p>Direct mode widget</p></section>`, "--json")
	if !strings.Contains(directOut, `"type": "htmlBlock"`) && !strings.Contains(directOut, `"type":"htmlBlock"`) {
		t.Fatalf("expected htmlBlock in --direct CLI mode, got:\n%s", directOut)
	}
}
