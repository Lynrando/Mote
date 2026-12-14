package shell

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestPhase5MultiVaultSwitcherModalAndSettingsFlow(t *testing.T) {
	bootPath := filepath.Join(t.TempDir(), "bootstrap.json")
	t.Setenv(config.EnvBootstrapConfig, bootPath)

	fx := newShellFixture(t)
	defer fx.cleanup()

	origDir := fx.st.DataDir()
	secondVault := filepath.Join(t.TempDir(), "ResearchVault")
	thirdVault := filepath.Join(t.TempDir(), "ArchiveVault")
	if err := os.MkdirAll(secondVault, 0o755); err != nil {
		t.Fatalf("MkdirAll secondVault: %v", err)
	}
	if err := os.MkdirAll(thirdVault, 0o755); err != nil {
		t.Fatalf("MkdirAll thirdVault: %v", err)
	}
	if err := config.RecordRecentVault(thirdVault); err != nil {
		t.Fatalf("RecordRecentVault(thirdVault): %v", err)
	}

	var switchedTo string
	var switchedOpts WorkspaceSwitchOptions
	fx.app.SetWorkspaceSwitcher(func(targetDir string, opts WorkspaceSwitchOptions) (string, error) {
		switchedTo = targetDir
		switchedOpts = opts
		return targetDir, nil
	})

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Open Switch Vault modal from Sidebar footer button.
	if err := tt.Click("Switch vault"); err != nil {
		t.Fatalf("click sidebar Switch vault button: %v", err)
	}
	tt.Frame()
	if !fx.app.IsVaultSwitcherOpen() || !tt.HasText("Switch Vault") || !tt.HasText("ArchiveVault") {
		t.Fatalf("expected Switch Vault dialog open with ArchiveVault; texts=%v", tt.Texts())
	}

	// 2. Use "Open Folder…" with deterministic directory picker override.
	fx.app.SetVaultDirPicker(func() (string, error) {
		return secondVault, nil
	})
	if err := tt.Click("Open Folder…"); err != nil {
		t.Fatalf("click Open Folder…: %v", err)
	}
	tt.Frame()

	if !config.SameDataDirPath(switchedTo, secondVault) || !switchedOpts.MarkOnboardingCompleted {
		t.Fatalf("expected live switch to %q with MarkOnboardingCompleted=true, got dir=%q opts=%+v", secondVault, switchedTo, switchedOpts)
	}
	recents := config.ListRecentVaults()
	var sawOrig, sawSecond bool
	for _, r := range recents {
		if config.SameDataDirPath(r.Path, origDir) {
			sawOrig = true
		}
		if config.SameDataDirPath(r.Path, secondVault) {
			sawSecond = true
		}
	}
	if !sawOrig || !sawSecond {
		t.Fatalf("expected both previous (%q) and new (%q) vaults recorded in RecentVaults, got %+v", origDir, secondVault, recents)
	}

	// 3. Verify Settings -> Sync & Data "Recent Vaults" list renders Active badge, Switch, and remove (×).
	fx.app.OpenSettingsSection(settingsSecSyncData)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Recent Vaults") || !tt.HasText("Active") || !tt.HasText("ResearchVault") {
		t.Fatalf("expected Recent Vaults section in Settings -> Sync & Data; texts=%v", tt.Texts())
	}
	fx.app.RemoveRecentVaultEntry(thirdVault)
	tt.Frame()
	for _, r := range config.ListRecentVaults() {
		if config.SameDataDirPath(r.Path, thirdVault) {
			t.Fatalf("expected ArchiveVault removed from recents, got %+v", config.ListRecentVaults())
		}
	}
}

func TestPhase5DeepLinkRoutingSplitAndHiddenSpaceAntiLeak(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a visible note with a heading, a collection with a record, and a hidden note + hidden collection.
	noteDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "Architecture Goals"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Native pure-Go rendering."}},
			},
		},
	})
	visNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "DeepLink Target Note",
		ContentJSON: noteDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote visNote: %v", err)
	}

	colDetail, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name: "Sprint Tracker",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	colRec, err := fx.ops.CreateCollectionRecord(ctx, colDetail.ID, noteops.CreateCollectionRecordInput{
		Title: "Ship Phase 5",
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord: %v", err)
	}

	hidNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:  "Classified Secret Plan",
		Hidden: model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote hidNote: %v", err)
	}
	hidCol, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name: "Private Ledger",
	})
	if err != nil {
		t.Fatalf("CreateCollection hidCol: %v", err)
	}
	if _, err := fx.ops.SetCollectionHidden(ctx, hidCol.ID, true); err != nil {
		t.Fatalf("SetCollectionHidden: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Navigate to note by case-insensitive title + heading via EnqueueDeepLink.
	if err := fx.app.EnqueueDeepLink("mote://note/deeplink%20target%20note?heading=Architecture+Goals"); err != nil {
		t.Fatalf("EnqueueDeepLink note: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.route != RouteNote || fx.app.activeNoteID != visNote.ID {
		t.Fatalf("expected RouteNote on %s, got route=%v activeNoteID=%q", visNote.ID, fx.app.route, fx.app.activeNoteID)
	}

	// 2. Copy Deep Link writes canonical mote:// URL to clipboard and shows "Link copied" toast.
	copied := fx.app.CopyCurrentDeepLink(nil)
	tt.Frame()
	wantLink := model.FormatDeepLink(model.DeepLinkTarget{Kind: model.DeepLinkNote, Ref: visNote.ID})
	if copied != wantLink || tt.Clipboard() != wantLink {
		t.Fatalf("CopyCurrentDeepLink = %q (clipboard=%q), want %q", copied, tt.Clipboard(), wantLink)
	}
	if !tt.HasText("Link copied") {
		t.Fatalf("expected 'Link copied' toast; texts=%v", tt.Texts())
	}

	// 3. Open board in Split View via ?split=1 while keeping primary RouteNote intact!
	if err := fx.app.OpenDeepLink("mote://board/" + fx.standaloneWBID + "?split=1"); err != nil {
		t.Fatalf("OpenDeepLink board split: %v", err)
	}
	tt.Frame()
	if fx.app.route != RouteNote || !fx.app.IsSplitOpen() || fx.app.SplitTarget().Kind != state.NavWhiteboard || fx.app.SplitTarget().ID != fx.standaloneWBID {
		t.Fatalf("expected primary RouteNote + secondary Whiteboard Split View, got route=%v split=%+v", fx.app.route, fx.app.SplitTarget())
	}
	fx.app.CloseSplitView()

	// 4. Open collection + row in Side-Peek via mote://collection/<name>?row=<title>.
	if err := fx.app.OpenDeepLink("mote://collection/Sprint%20Tracker?row=Ship%20Phase%205"); err != nil {
		t.Fatalf("OpenDeepLink collection+row: %v", err)
	}
	tt.Frame()
	if fx.app.route != RouteCollection || fx.app.colState().peekNoteID != colRec.ID {
		t.Fatalf("expected RouteCollection with Side-Peek on %s, got route=%v peek=%q", colRec.ID, fx.app.route, fx.app.colState().peekNoteID)
	}

	// 5. Strict Hidden Space Anti-Leak Guard: outside RouteHidden, hidden note/collection/graph links
	// MUST NOT leak into foreground history or Split View, and MUST show the Hidden Space toast.
	histBefore := fx.st.History().Current()
	for _, hiddenURL := range []string{
		"mote://note/" + hidNote.ID,
		"mote://note/Classified%20Secret%20Plan?split=1",
		"mote://collection/" + hidCol.ID,
		"mote://graph?note=" + hidNote.ID,
	} {
		if err := fx.app.OpenDeepLink(hiddenURL); err != nil {
			t.Fatalf("OpenDeepLink(%q) unexpected error: %v", hiddenURL, err)
		}
		tt.Frame()
		if !fx.st.History().Current().Equal(histBefore) {
			t.Fatalf("Hidden anti-leak violated for %q: foreground history changed from %+v to %+v", hiddenURL, histBefore, fx.st.History().Current())
		}
		if fx.app.IsSplitOpen() {
			t.Fatalf("Hidden anti-leak violated for %q: Split View opened on %+v", hiddenURL, fx.app.SplitTarget())
		}
	}
	if !tt.HasText("Hidden Space") || !tt.HasText("Unlock or open Hidden Space (⌘⇧H) to view this item") {
		t.Fatalf("expected Hidden Space anti-leak toast; texts=%v", tt.Texts())
	}

	// 6. Search and Graph deep links.
	if err := fx.app.OpenDeepLink("mote://graph?note=" + visNote.ID[:13]); err != nil {
		t.Fatalf("OpenDeepLink graph: %v", err)
	}
	tt.Frame()
	if fx.app.route != RouteGraph || fx.app.graphFocusedNoteID() != visNote.ID {
		t.Fatalf("expected RouteGraph focused on %s, got route=%v focus=%q", visNote.ID, fx.app.route, fx.app.graphFocusedNoteID())
	}

	if err := fx.app.OpenDeepLink("mote://search?q=Architecture"); err != nil {
		t.Fatalf("OpenDeepLink search: %v", err)
	}
	tt.Frame()
	if !fx.app.CommandSearchOpen() || fx.app.searchQuery != "Architecture" {
		t.Fatalf("expected ⌘K open with query 'Architecture', got open=%v query=%q", fx.app.CommandSearchOpen(), fx.app.searchQuery)
	}
}

func TestPhase5SplitViewOpenEditSyncSwapAndWorkspaceReset(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Primary Pane Note"})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Secondary Split Note"})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenNote(noteA.ID)
	fx.app.OpenSplitNote(noteB.ID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if !fx.app.IsSplitOpen() || fx.app.split.noteID != noteB.ID {
		t.Fatalf("expected Split View open on %s, got open=%v splitNoteID=%q", noteB.ID, fx.app.IsSplitOpen(), fx.app.split.noteID)
	}

	// Clamp ratio verification [0.32, 0.68].
	fx.app.SetSplitRatio(0.10)
	if fx.app.SplitRatio() != 0.32 {
		t.Fatalf("expected min clamped ratio 0.32, got %.2f", fx.app.SplitRatio())
	}
	fx.app.SetSplitRatio(0.92)
	if fx.app.SplitRatio() != 0.68 {
		t.Fatalf("expected max clamped ratio 0.68, got %.2f", fx.app.SplitRatio())
	}

	// Edit secondary Split View note and flush to SQLite.
	fx.app.split.noteTitle = "Edited In Split View"
	updatedBody, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Saved from right split pane."}},
			},
		},
	})
	fx.app.ensureSplitNoteEditor().SetDocument(noteB.ID, updatedBody)
	fx.app.markSplitNoteDirty(noteB.ID)
	if err := fx.app.FlushSplitView(); err != nil {
		t.Fatalf("FlushSplitView: %v", err)
	}

	reloadedB, err := fx.ops.GetNote(ctx, noteB.ID)
	if err != nil {
		t.Fatalf("GetNote B: %v", err)
	}
	if reloadedB.Title != "Edited In Split View" || !strings.Contains(reloadedB.PlainText, "Saved from right split pane.") {
		t.Fatalf("expected split edits persisted, got title=%q text=%q", reloadedB.Title, reloadedB.PlainText)
	}

	// Swap panes -> noteB becomes primary, noteA becomes secondary.
	fx.app.SwapSplitPanes()
	tt.Frame()
	if fx.app.activeNoteID != noteB.ID || fx.app.split.target.ID != noteA.ID {
		t.Fatalf("expected swapped panes (primary=%s, split=%s), got primary=%s split=%s",
			noteB.ID, noteA.ID, fx.app.activeNoteID, fx.app.split.target.ID)
	}

	// Same-note live sync: open noteB in BOTH panes, edit in Split View, verify primary mirrors it without stale overwrite.
	fx.app.OpenSplitNote(noteB.ID)
	tt.Frame()
	extVerBefore := fx.app.noteExtVer
	sameNoteBody, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Synced across identical panes."}},
			},
		},
	})
	fx.app.ensureSplitNoteEditor().SetDocument(noteB.ID, sameNoteBody)
	fx.app.markSplitNoteDirty(noteB.ID)
	if fx.app.noteExtVer <= extVerBefore {
		t.Fatalf("expected primary noteExtVer bumped on same-note split edit (%d -> %d)", extVerBefore, fx.app.noteExtVer)
	}
	fx.app.FlushAll()
	reloadedSame, err := fx.ops.GetNote(ctx, noteB.ID)
	if err != nil || !strings.Contains(reloadedSame.PlainText, "Synced across identical panes.") {
		t.Fatalf("expected same-note sync preserved after FlushAll, got %+v err=%v", reloadedSame, err)
	}

	// ResetAfterWorkspaceSwitch clears Split View state cleanly.
	fx.app.ResetAfterWorkspaceSwitch(false)
	if fx.app.IsSplitOpen() || fx.app.split.noteID != "" || fx.app.split.note != nil {
		t.Fatalf("expected Split View cleared on ResetAfterWorkspaceSwitch, got open=%v id=%q", fx.app.IsSplitOpen(), fx.app.split.noteID)
	}
}

func TestPhase5KnowledgeGraphNodesEdgesHiddenIsolationAndSettling(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	hub, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Graph Hub"})
	if err != nil {
		t.Fatalf("CreateNote hub: %v", err)
	}
	spokeDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "Connected to "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  hub.ID,
						"label":     hub.Title,
						"rawTarget": hub.Title,
					}},
				},
			},
		},
	})
	spoke, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Graph Spoke",
		ContentJSON: spokeDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote spoke: %v", err)
	}

	// Create a hidden note linking to hub -> MUST NOT appear in foreground GraphSnapshot(false)!
	hidNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Hidden Graph Secret",
		ContentJSON: spokeDoc,
		Hidden:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote hidNote: %v", err)
	}

	// Create a standalone whiteboard with hub attached as a noteCard.
	wbScene, _ := json.Marshal(map[string]any{
		"version":  1,
		"viewport": map[string]any{"x": 0, "y": 0, "zoom": 1},
		"elements": []any{
			map[string]any{
				"id":     "el-card-1",
				"type":   "noteCard",
				"noteId": hub.ID,
				"x":      20, "y": 20, "width": 220, "height": 140,
			},
		},
	})
	board, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title: "Graph Architecture Board",
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	wbSceneRaw := json.RawMessage(wbScene)
	if _, err := fx.ops.UpdateWhiteboard(ctx, board.ID, noteops.UpdateWhiteboardInput{
		SceneJSON: &wbSceneRaw,
	}); err != nil {
		t.Fatalf("UpdateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	nodes, edges := fx.app.GraphSnapshot(false)
	nodeIDs := make(map[string]GraphNode, len(nodes))
	for _, n := range nodes {
		nodeIDs[n.ID] = n
	}
	if _, ok := nodeIDs[hub.ID]; !ok {
		t.Fatalf("expected hub note %s in graph nodes", hub.ID)
	}
	if _, ok := nodeIDs[spoke.ID]; !ok {
		t.Fatalf("expected spoke note %s in graph nodes", spoke.ID)
	}
	if _, ok := nodeIDs[board.ID]; !ok {
		t.Fatalf("expected whiteboard %s in graph nodes", board.ID)
	}
	if _, leaked := nodeIDs[hidNote.ID]; leaked {
		t.Fatalf("Hidden Space anti-leak violated: hidden note %s appeared in foreground graph!", hidNote.ID)
	}

	hasEdge := func(aID, bID string) bool {
		for _, e := range edges {
			if (e.SourceID == aID && e.TargetID == bID) || (e.SourceID == bID && e.TargetID == aID) {
				return true
			}
			if e.SourceID == hidNote.ID || e.TargetID == hidNote.ID {
				t.Fatalf("Hidden Space anti-leak violated: edge references hidden note %s!", hidNote.ID)
			}
		}
		return false
	}
	if !hasEdge(spoke.ID, hub.ID) {
		t.Fatalf("expected wikilink edge between spoke and hub, edges=%+v", edges)
	}
	if !hasEdge(board.ID, hub.ID) {
		t.Fatalf("expected attached-note edge between board and hub, edges=%+v", edges)
	}

	// Render RouteGraph headlessly and verify controls + simulation settles to 0% idle CPU.
	fx.app.OpenGraphView(hub.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	for i := 0; i < 250 && !fx.app.IsGraphSimulationSettled(); i++ {
		tt.Frame()
	}
	if !fx.app.IsGraphSimulationSettled() {
		t.Fatal("expected force-directed graph simulation to damp and settle to 0% idle CPU")
	}
	for _, wantText := range []string{"Global", "Local", "Type", "Folder", "Tag", "Reset view"} {
		if !tt.HasText(wantText) {
			t.Fatalf("expected Graph View control %q; texts=%v", wantText, tt.Texts())
		}
	}
}

func TestPhase5KnowledgeGraphPointerMoveZoomAndPanDoNotPanic(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	n1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Knowledge Graph Anchor Note",
	})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	linkDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  n1.ID,
						"label":     n1.Title,
						"rawTarget": n1.Title,
					}},
				},
			},
		},
	})
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Knowledge Graph Neighbor Note",
		ContentJSON: linkDoc,
	}); err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenGraphView(n1.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Pointer move, wheel zoom, and pan drag deliver InputEvent outside inFrame;
	// HandleInput must use cached build/draw bounds rather than an expired ui.Element.
	tt.Move(640, 420)
	tt.Frame()

	gs := fx.app.graphUI()
	graphStateMu.Lock()
	zoomBefore := gs.zoom
	panXBefore := gs.panX
	graphStateMu.Unlock()

	tt.Wheel(640, 420, 0, -120)
	tt.Frame()

	tt.Press(200, 200)
	tt.Move(260, 240)
	tt.Release(260, 240)
	tt.Frame()

	graphStateMu.Lock()
	zoomAfter := gs.zoom
	panXAfter := gs.panX
	graphStateMu.Unlock()

	if zoomAfter <= zoomBefore {
		t.Fatalf("expected wheel zoom-in to increase graph zoom (%.3f -> %.3f)", zoomBefore, zoomAfter)
	}
	if panXAfter == panXBefore {
		t.Fatalf("expected canvas pan drag to change panX (%.2f -> %.2f)", panXBefore, panXAfter)
	}
}

func TestPhase5SplitViewDividerDragResizesWithoutPanic(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	n1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Split Left"})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Split Right"})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenNote(n1.ID)
	fx.app.OpenSplitNote(n2.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	ratioBefore := fx.app.SplitRatio()
	// Sweep across center region to hit the 6pt draggable divider and drag it right.
	for x := float32(600); x <= 800; x += 3 {
		tt.Press(x, 420)
		if fx.app.split.resizing {
			tt.Move(x+60, 420)
			tt.Frame()
			tt.Release(x+60, 420)
			tt.Frame()
			break
		}
		tt.Release(x, 420)
	}
	if fx.app.SplitRatio() <= ratioBefore {
		t.Fatalf("expected dragging Split View divider right to increase ratio (%.3f -> %.3f)", ratioBefore, fx.app.SplitRatio())
	}
}

func TestPhase5UnlinkedMentionsTabOneClickLinkAndToastUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	targetNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Project Nebula",
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	mentionBody, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "We are launching Project Nebula next Tuesday."}},
			},
		},
	})
	sourceNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Weekly Launch Notes",
		ContentJSON: mentionBody,
	})
	if err != nil {
		t.Fatalf("CreateNote source: %v", err)
	}
	// Hidden note mentioning "Project Nebula" MUST NOT appear in foreground Unlinked Mentions!
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Hidden Nebula Mention",
		ContentJSON: mentionBody,
		Hidden:      model.FlexBool(true),
	}); err != nil {
		t.Fatalf("CreateNote hidden mention: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenNote(targetNote.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Unlinked (1)") || !tt.HasText("Weekly Launch Notes") {
		t.Fatalf("expected Unlinked (1) with Weekly Launch Notes (excluding hidden mention); texts=%v", tt.Texts())
	}
	if tt.HasText("Hidden Nebula Mention") {
		t.Fatal("Hidden Space anti-leak violated in Unlinked Mentions!")
	}

	// Verify 40pt References header height (UI_UX_SPEC.md §2.3 & §5).
	if tabRect, ok := tt.Find("Unlinked (1)"); !ok || math.Abs(float64(tabRect.H-40)) > 0.5 {
		t.Fatalf("expected 40pt References header tab height, got ok=%v rect=%+v", ok, tabRect)
	}

	// Click "Link" button -> converts plain-text mention into a wikilink and shows ToastUndo.
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click Link button: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Backlinks (1)") || !tt.HasText("Unlinked (0)") {
		t.Fatalf("expected Backlinks (1) and Unlinked (0) after linking; texts=%v", tt.Texts())
	}
	if !tt.HasText("Undo") {
		t.Fatalf("expected ToastUndo with 'Undo' action; texts=%v", tt.Texts())
	}

	// Click "Undo" -> restores sourceNote's prior unlinked revision!
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo on ToastUndo: %v", err)
	}
	tt.Frame()
	tt.Frame()

	mentionsAfterUndo, err := fx.ops.GetUnlinkedMentions(ctx, targetNote.ID, noteops.VisibilityExcludeHidden)
	if err != nil || len(mentionsAfterUndo) != 1 || mentionsAfterUndo[0].SourceNoteID != sourceNote.ID {
		t.Fatalf("expected unlinked mention restored after Undo, got %+v err=%v", mentionsAfterUndo, err)
	}
}

func TestPhase5EditorAndHTMLBridgeCallbacks(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	secDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "Key Findings"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Zero CGO pure-Go SQLite."}},
			},
		},
	})
	visTarget, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Transclusion Source",
		ContentJSON: secDoc,
		Tags:        []string{"arch"},
	})
	if err != nil {
		t.Fatalf("CreateNote visTarget: %v", err)
	}
	hidTarget, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Hidden Transclusion",
		ContentJSON: secDoc,
		Hidden:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote hidTarget: %v", err)
	}

	visCol, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Metrics DB"})
	if err != nil {
		t.Fatalf("CreateCollection visCol: %v", err)
	}
	if _, err := fx.ops.CreateCollectionRecord(ctx, visCol.ID, noteops.CreateCollectionRecordInput{Title: "Q4 Revenue"}); err != nil {
		t.Fatalf("CreateCollectionRecord: %v", err)
	}
	hidCol, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Hidden Metrics"})
	if err != nil {
		t.Fatalf("CreateCollection hidCol: %v", err)
	}
	if _, err := fx.ops.SetCollectionHidden(ctx, hidCol.ID, true); err != nil {
		t.Fatalf("SetCollectionHidden: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	deps := fx.app.buildEditorDeps()

	// 1. GetNoteHoverPreview + Hidden Space anti-leak
	if hov, ok := deps.GetNoteHoverPreview(visTarget.ID, ""); !ok || hov == nil || hov.Title != "Transclusion Source" {
		t.Fatalf("unexpected GetNoteHoverPreview for visible note: ok=%v hov=%+v", ok, hov)
	}
	if hov, ok := deps.GetNoteHoverPreview(hidTarget.ID, ""); ok || hov != nil {
		t.Fatalf("expected hidden note rejected by GetNoteHoverPreview, got %+v", hov)
	}

	// 2. FetchNotePreview (transclusion ![[Note#Heading]]) + Hidden Space anti-leak
	if prev, ok := deps.FetchNotePreview("Transclusion Source", "Key Findings", ""); !ok || prev == nil || !prev.Found || !strings.Contains(prev.PlainExcerpt, "Zero CGO") {
		t.Fatalf("unexpected FetchNotePreview: ok=%v prev=%+v", ok, prev)
	}
	if prev, ok := deps.FetchNotePreview(hidTarget.ID, "", ""); ok || prev != nil {
		t.Fatalf("expected hidden note rejected by FetchNotePreview, got %+v", prev)
	}

	// 3. OnConvertMermaidToWhiteboard
	wbID, wbTitle, err := deps.OnConvertMermaidToWhiteboard("flowchart LR\n  A[Client] --> B[SQLite]")
	if err != nil || wbID == "" || wbTitle == "" {
		t.Fatalf("OnConvertMermaidToWhiteboard failed: id=%q title=%q err=%v", wbID, wbTitle, err)
	}
	convertedWB, err := fx.ops.GetWhiteboard(ctx, wbID)
	if err != nil || convertedWB == nil || len(convertedWB.SceneJSON) == 0 || !strings.Contains(convertedWB.ThumbnailSVG, "<svg") {
		t.Fatalf("expected converted embedded whiteboard with SceneJSON and SVG, got %+v err=%v", convertedWB, err)
	}

	// 4. GetBlobBytes
	up, err := deps.OnUploadBlob("sample.bin", "application/octet-stream", []byte("0123456789abcdef"))
	if err != nil {
		t.Fatalf("OnUploadBlob: %v", err)
	}
	if gotBytes := deps.GetBlobBytes(up.SHA256, 8); string(gotBytes) != "01234567" {
		t.Fatalf("GetBlobBytes(maxBytes=8) = %q, want %q", string(gotBytes), "01234567")
	}

	// 5. HTML Bridge: QueryCollectionForHTMLBridge + NavigateFromHTMLBridge
	rawColJSON, err := fx.app.QueryCollectionForHTMLBridge("Metrics DB", "", 10)
	if err != nil || !strings.Contains(string(rawColJSON), "Q4 Revenue") {
		t.Fatalf("QueryCollectionForHTMLBridge visible failed: json=%s err=%v", string(rawColJSON), err)
	}
	if _, err := fx.app.QueryCollectionForHTMLBridge(hidCol.ID, "", 10); err == nil {
		t.Fatal("expected QueryCollectionForHTMLBridge to reject EffectiveHidden collection outside RouteHidden")
	}

	fx.app.NavigateFromHTMLBridge("[[Transclusion Source#Key Findings]]", true)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if !fx.app.IsSplitOpen() || fx.app.SplitTarget().ID != visTarget.ID {
		t.Fatalf("expected NavigateFromHTMLBridge(split=true) to open %s in Split View, got %+v", visTarget.ID, fx.app.SplitTarget())
	}
}
