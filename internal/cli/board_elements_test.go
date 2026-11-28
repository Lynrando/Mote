package cli_test

import (
	"bytes"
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
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/whiteboard"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func execCLI(t *testing.T, r *cli.Runner, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	cp := *r
	cp.In = strings.NewReader("")
	cp.Out = &out
	cp.ErrOut = &errOut
	cp.StdinIsTTY = true
	if err := cp.Run(context.Background(), args); err != nil {
		t.Fatalf("cli %v failed: %v\nstderr: %s\nstdout: %s", args, err, errOut.String(), out.String())
	}
	return out.String()
}

func TestCLIBoardAndCanvasAliasLiveHTTPAndSSE(t *testing.T) {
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

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		NoteOps:     noteops.NewService(store, broker),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-cli-canvas-test",
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	runner := &cli.Runner{HTTPClient: ts.Client()}
	drainWhiteboardSSE := func() {
		t.Helper()
		select {
		case evt := <-sseCh:
			if evt.Entity != "whiteboard" {
				// drain until whiteboard event
				for {
					select {
					case next := <-sseCh:
						if next.Entity == "whiteboard" {
							return
						}
					case <-time.After(time.Second):
						t.Fatalf("expected whiteboard SSE event, last got %+v", evt)
					}
				}
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for whiteboard SSE event")
		}
	}

	// Setup folder & note
	execCLI(t, runner, "--server", ts.URL, "folder", "create", "Design/Specs")
	noteOut := execCLI(t, runner, "--server", ts.URL, "add", "--title", "Canvas UX Guide", "Quiet paper tones #design", "--json")
	var createdNote noteops.NoteDetail
	if err := json.Unmarshal([]byte(noteOut), &createdNote); err != nil {
		t.Fatalf("decode note: %v", err)
	}

	// 1. Create canvas via `mote canvas new` alias!
	wbJSON := execCLI(t, runner, "--server", ts.URL, "canvas", "new", "Initial Draft", "--json")
	var wb model.Whiteboard
	if err := json.Unmarshal([]byte(wbJSON), &wb); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	drainWhiteboardSSE()

	// 2. Rename, pin, unpin, move to folder, move to root (by case-insensitive title!)
	renOut := execCLI(t, runner, "--server", ts.URL, "board", "rename", "initial draft", "Product / Architecture Flow")
	if !strings.Contains(renOut, "Product / Architecture Flow") {
		t.Fatalf("unexpected rename output: %s", renOut)
	}
	drainWhiteboardSSE()

	execCLI(t, runner, "--server", ts.URL, "canvas", "pin", "Product / Architecture Flow")
	drainWhiteboardSSE()

	mvFolderJSON := execCLI(t, runner, "--server", ts.URL, "board", "mv", "Product / Architecture Flow", "--folder", "Design/Specs", "--json")
	var movedWB model.Whiteboard
	_ = json.Unmarshal([]byte(mvFolderJSON), &movedWB)
	if movedWB.FolderID == nil || !movedWB.Pinned {
		t.Fatalf("expected folder_id set and pinned=true, got %+v", movedWB)
	}
	drainWhiteboardSSE()

	mvRootJSON := execCLI(t, runner, "--server", ts.URL, "canvas", "mv", "Product / Architecture Flow", "--root", "--json")
	_ = json.Unmarshal([]byte(mvRootJSON), &movedWB)
	if movedWB.FolderID != nil {
		t.Fatalf("expected folder_id nil after --root, got %+v", movedWB)
	}
	drainWhiteboardSSE()

	execCLI(t, runner, "--server", ts.URL, "board", "unpin", "Product / Architecture Flow")
	drainWhiteboardSSE()

	// 3. Add rect, sticky, diamond, noteCard via `element add`
	rectRaw := execCLI(t, runner, "--server", ts.URL, "canvas", "element", "add", "Product / Architecture Flow",
		"--type", "rect", "--text", "Desktop GPU Shell", "--x", "80", "--y", "100", "--w", "180", "--h", "96",
		"--fill", "tint-blue", "--stroke", "blue", "--json")
	var rectMut noteops.WhiteboardElementMutationResult
	if err := json.Unmarshal([]byte(rectRaw), &rectMut); err != nil {
		t.Fatalf("decode rect add: %v", err)
	}
	drainWhiteboardSSE()

	stickyRaw := execCLI(t, runner, "--server", ts.URL, "board", "element", "add", "Product / Architecture Flow",
		"--type", "sticky", "--text", "Zero raw JSON needed!", "--tone", "rose", "--json")
	var stickyMut noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(stickyRaw), &stickyMut)
	drainWhiteboardSSE()

	diamondRaw := execCLI(t, runner, "--server", ts.URL, "canvas", "element", "add", "Product / Architecture Flow",
		"--type", "diamond", "--text", "SSE Connected?", "--x", "380", "--y", "100", "--w", "160", "--h", "96",
		"--stroke-style", "dashed", "--json")
	var diamondMut noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(diamondRaw), &diamondMut)
	drainWhiteboardSSE()

	cardRaw := execCLI(t, runner, "--server", ts.URL, "board", "element", "add", "Product / Architecture Flow",
		"--type", "noteCard", "--note", createdNote.ID[:10], "--x", "380", "--y", "300", "--mode", "compact", "--json")
	var cardMut noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(cardRaw), &cardMut)
	drainWhiteboardSSE()

	// 4. Connect elements (straight + curved) using short element prefixes!
	conn1Raw := execCLI(t, runner, "--server", ts.URL, "canvas", "element", "connect",
		"Product / Architecture Flow", rectMut.Element.ID[:10], diamondMut.Element.ID[:11],
		"--label", "Probe 150ms", "--routing", "straight", "--color", "blue", "--json")
	var conn1Mut noteops.WhiteboardElementMutationResult
	if err := json.Unmarshal([]byte(conn1Raw), &conn1Mut); err != nil {
		t.Fatalf("decode connect 1: %v", err)
	}
	if conn1Mut.Element.StartBinding == nil || conn1Mut.Element.StartBinding.Anchor != "right" ||
		conn1Mut.Element.EndBinding == nil || conn1Mut.Element.EndBinding.Anchor != "left" {
		t.Fatalf("expected auto right->left binding, got %+v", conn1Mut.Element)
	}
	drainWhiteboardSSE()

	conn2Raw := execCLI(t, runner, "--server", ts.URL, "board", "element", "connect",
		"Product / Architecture Flow", diamondMut.Element.ID[:11], cardMut.Element.ID[:9],
		"--label", "Live Sync", "--routing", "curved", "--style", "dashed", "--color", "emerald", "--json")
	var conn2Mut noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(conn2Raw), &conn2Mut)
	drainWhiteboardSSE()

	// 5. Update element & list elements
	execCLI(t, runner, "--server", ts.URL, "canvas", "element", "update",
		"Product / Architecture Flow", stickyMut.Element.ID[:10],
		"--text", "Updated sticky copy", "--tone", "sky")
	drainWhiteboardSSE()

	lsHuman := execCLI(t, runner, "--server", ts.URL, "board", "element", "ls", "Product / Architecture Flow")
	for _, want := range []string{"Desktop GPU Shell", "[sky] Updated sticky copy", "Probe 150ms", "Canvas UX Guide [compact]"} {
		if !strings.Contains(lsHuman, want) {
			t.Fatalf("expected %q in element ls output:\n%s", want, lsHuman)
		}
	}

	// 6. Export SVG (stdout + --out file) & verify desktop whiteboard.ParseScene compatibility!
	svgFile := filepath.Join(t.TempDir(), "exports", "arch.svg")
	execCLI(t, runner, "--server", ts.URL, "canvas", "svg", "Product / Architecture Flow", "--out", svgFile)
	svgBytes, err := os.ReadFile(svgFile)
	if err != nil || !strings.HasPrefix(string(svgBytes), "<svg ") || !strings.Contains(string(svgBytes), "Desktop GPU Shell") {
		t.Fatalf("unexpected exported SVG file (err=%v): %s", err, string(svgBytes))
	}

	showRaw := execCLI(t, runner, "--server", ts.URL, "canvas", "show", "Product / Architecture Flow", "--json")
	var fullBoard model.Whiteboard
	if err := json.Unmarshal([]byte(showRaw), &fullBoard); err != nil {
		t.Fatalf("decode board show: %v", err)
	}
	var strictScene whiteboard.Scene
	if err := json.Unmarshal(fullBoard.SceneJSON, &strictScene); err != nil {
		t.Fatalf("strict whiteboard.Scene unmarshal failed: %v", err)
	}
	decoded := whiteboard.ParseScene(fullBoard.SceneJSON)
	if len(decoded.Elements) != 6 {
		t.Fatalf("expected 6 decoded desktop elements, got %d", len(decoded.Elements))
	}

	// 7. Delete one element & clear canvas
	execCLI(t, runner, "--server", ts.URL, "board", "element", "rm", "Product / Architecture Flow", conn2Mut.Element.ID[:10])
	drainWhiteboardSSE()

	clearJSON := execCLI(t, runner, "--server", ts.URL, "canvas", "clear", "Product / Architecture Flow", "--json")
	var clearedWB model.Whiteboard
	_ = json.Unmarshal([]byte(clearJSON), &clearedWB)
	if clearedWB.ElementCount != 0 {
		t.Fatalf("expected 0 elements after clear, got %d", clearedWB.ElementCount)
	}
}

func TestCLICanvasDirectOfflineZeroServerWorkflow(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "direct-canvas")
	runner := &cli.Runner{}

	execCLI(t, runner, "--direct", "--data", dataDir, "add", "--title", "Offline Design Note", "Local SQLite WAL")
	execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "new", "Offline Canvas")
	execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "pin", "Offline Canvas")

	r1 := execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "element", "add", "Offline Canvas",
		"--type", "rect", "--text", "SQLite WAL", "--x", "60", "--y", "80", "--json")
	var m1 noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(r1), &m1)

	r2 := execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "element", "add", "Offline Canvas",
		"--type", "noteCard", "--note", "Offline Design Note", "--x", "360", "--y", "80", "--mode", "expanded", "--json")
	var m2 noteops.WhiteboardElementMutationResult
	_ = json.Unmarshal([]byte(r2), &m2)

	execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "element", "connect", "Offline Canvas",
		m1.Element.ID[:9], m2.Element.ID[:9], "--label", "persists", "--routing", "curved")

	svgOut := execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "svg", "Offline Canvas")
	if !strings.HasPrefix(strings.TrimSpace(svgOut), "<svg ") || !strings.Contains(svgOut, "Offline Design Note") {
		t.Fatalf("unexpected direct SVG output:\n%s", svgOut)
	}

	showOut := execCLI(t, runner, "--direct", "--data", dataDir, "canvas", "show", "Offline Canvas", "--json")
	var wb model.Whiteboard
	if err := json.Unmarshal([]byte(showOut), &wb); err != nil {
		t.Fatalf("decode offline board: %v", err)
	}
	var scene whiteboard.Scene
	if err := json.Unmarshal(wb.SceneJSON, &scene); err != nil || len(scene.Elements) != 3 {
		t.Fatalf("expected 3 valid desktop elements in direct mode: err=%v len=%d", err, len(scene.Elements))
	}
}
