package shell

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

func TestWhiteboardDocMenuDeduplicated(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "System Topology"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	fx.app.OpenWhiteboard(wb.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("open Whiteboard '⋯' doc menu: %v", err)
	}
	tt.Frame()

	// Must NOT duplicate bottom-dock actions inside the top-right '⋯' doc menu!
	if tt.HasText("Attach Note") {
		t.Fatalf("Whiteboard '⋯' doc menu still contains redundant 'Attach Note'; texts=%v", tt.Texts())
	}
	for _, node := range tt.AccessAll() {
		// Top-right doc menu sits in the upper half of the window (Y < 500), whereas bottom dock sits at Y > 750.
		if node.Bounds.Y < 500 && (node.Name == "Undo" || node.Name == "Redo" || node.Name == "Attach Note") {
			t.Fatalf("Whiteboard '⋯' doc menu still contains redundant dock action %q at %+v", node.Name, node.Bounds)
		}
	}

	for _, node := range tt.AccessAll() {
		if node.Bounds.Y > HeaderH && node.Bounds.Y < 500 && (node.Name == "Add to Favorites" || node.Name == "Remove from Favorites") {
			t.Fatalf("Whiteboard '⋯' doc menu must NOT duplicate adjacent Topbar Star button (%q at %+v)", node.Name, node.Bounds)
		}
	}

	// Must keep clean document-level actions and progressive Share & Export submenu.
	for _, want := range []string{"Focus mode", "Duplicate", "Move to…", "Share & Export", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("Whiteboard '⋯' doc menu missing document action %q; texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("Share & Export"); err != nil {
		t.Fatalf("open Whiteboard Share & Export submenu: %v", err)
	}
	tt.Frame()
	for _, subWant := range []string{"Copy Deep Link", "Copy Mermaid", "Export PNG…", "Export SVG…", "Export Mermaid…"} {
		if !tt.HasText(subWant) {
			t.Fatalf("Whiteboard Share & Export submenu missing %q; texts=%v", subWant, tt.Texts())
		}
	}
}

func TestWhiteboardTitleClearStaysInSync(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Architecture Map"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	fx.app.OpenWhiteboard(wb.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if fx.app.wbTitle != "Architecture Map" {
		t.Fatalf("expected initial wbTitle='Architecture Map', got %q", fx.app.wbTitle)
	}

	// Clear title in topbar input and press Enter -> persists "Untitled Canvas" and stays in sync!
	if err := tt.Click("Canvas title"); err != nil {
		t.Fatalf("focus Canvas title input: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if fx.app.wbTitle != "Untitled Canvas" {
		t.Fatalf("expected cleared topbar wbTitle synced to 'Untitled Canvas', got %q", fx.app.wbTitle)
	}
	persisted, err := fx.ops.GetWhiteboard(ctx, wb.ID)
	if err != nil {
		t.Fatalf("GetWhiteboard: %v", err)
	}
	if persisted.Title != "Untitled Canvas" {
		t.Fatalf("expected persisted whiteboard title 'Untitled Canvas', got %q", persisted.Title)
	}

	// Rename to non-empty, then clear again and blur by clicking canvas -> also syncs cleanly to "Untitled Canvas"!
	fx.app.saveWhiteboardTitle(wb.ID, "Temporary Name")
	tt.Frame()
	if err := tt.Click("Canvas title"); err != nil {
		t.Fatalf("refocus Canvas title input: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	// Blur by clicking canvas center.
	tt.ClickAt(700, 420)
	tt.Frame()
	tt.Frame()

	if fx.app.wbTitle != "Untitled Canvas" {
		t.Fatalf("expected blurred empty topbar wbTitle synced to 'Untitled Canvas', got %q", fx.app.wbTitle)
	}
	persisted2, err := fx.ops.GetWhiteboard(ctx, wb.ID)
	if err != nil {
		t.Fatalf("GetWhiteboard after blur: %v", err)
	}
	if persisted2.Title != "Untitled Canvas" {
		t.Fatalf("expected persisted whiteboard title after blur 'Untitled Canvas', got %q", persisted2.Title)
	}
}

func TestWhiteboardStandaloneAndEmbeddedEscapeFlowAndErrorToast(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Host Spec Note"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	sceneRaw, err := whiteboard.MarshalScene(whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{
				ID:          "box_1",
				Type:        whiteboard.ElementRect,
				X:           200,
				Y:           180,
				Width:       160,
				Height:      90,
				StrokeColor: "#336df4",
				FillColor:   "tint-blue",
				StrokeWidth: 2,
				Opacity:     1,
				Text:        "Initial Node",
			},
		},
	})
	if err != nil {
		t.Fatalf("MarshalScene: %v", err)
	}
	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Embedded Flow Board",
		SceneJSON: sceneRaw,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// --- 1. Embedded Whiteboard Modal layered Esc ---
	fx.app.OpenNote(note.ID)
	tt.Frame()
	fx.app.openWhiteboardModal(wb.ID)
	tt.Frame()
	tt.Frame()

	cv, ok := fx.app.wbModalHandle.(*whiteboard.Canvas)
	if !ok || cv == nil {
		t.Fatalf("expected *whiteboard.Canvas handle for embedded modal, got %T", fx.app.wbModalHandle)
	}

	// Open Shapes popover -> 1st Esc closes popover without closing modal.
	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("click Shapes in embedded modal: %v", err)
	}
	tt.Frame()
	if !cv.ShapesMenuOpen() {
		t.Fatal("expected Shapes popover open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.wbModalOpen || cv.ShapesMenuOpen() {
		t.Fatalf("expected 1st Esc to close Shapes popover and keep modal open; modal=%v shapes=%v", fx.app.wbModalOpen, cv.ShapesMenuOpen())
	}

	// Switch to Rectangle tool -> Esc returns to Select without closing modal.
	tt.Key(0, ui.KeyR)
	tt.Frame()
	if cv.ActiveTool() != whiteboard.ToolRect {
		t.Fatalf("expected ToolRect after pressing R, got %s", cv.ActiveTool())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.wbModalOpen || cv.ActiveTool() != whiteboard.ToolSelect {
		t.Fatalf("expected Esc to return to ToolSelect and keep modal open; modal=%v tool=%s", fx.app.wbModalOpen, cv.ActiveTool())
	}

	// Select box_1 -> double-click inline edit -> type -> Esc cancels & reverts without closing modal!
	clickX, clickY := float32(280), float32(225)
	tt.ClickAt(clickX, clickY)
	tt.Frame()
	if len(cv.SelectedIDs()) == 0 {
		// Fall back to direct click on the modal's offset rect coordinate (modal has Margin(24)).
		clickX, clickY = 304, 249
		tt.ClickAt(clickX, clickY)
		tt.Frame()
	}
	if len(cv.SelectedIDs()) == 0 {
		t.Fatalf("expected box_1 selected inside embedded modal")
	}
	// Two rapid clicks at the same coordinate trigger double-click inline text editing.
	tt.ClickAt(clickX, clickY)
	tt.ClickAt(clickX, clickY)
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Should Revert")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.wbModalOpen {
		t.Fatal("expected Esc during inline text edit inside embedded modal to cancel edit without closing modal")
	}
	if got := cv.Scene().Elements[0].Text; got != "Initial Node" {
		t.Fatalf("expected Esc inside embedded modal inline edit to revert text to 'Initial Node', got %q", got)
	}

	// Next Esc clears selection without closing modal.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.wbModalOpen || len(cv.SelectedIDs()) != 0 {
		t.Fatalf("expected Esc to clear selection and keep modal open; modal=%v sel=%v", fx.app.wbModalOpen, cv.SelectedIDs())
	}

	// Now canvas is completely idle -> next Esc closes Embedded Whiteboard Modal cleanly!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.wbModalOpen {
		t.Fatal("expected Esc on clean idle embedded whiteboard canvas to close modal")
	}

	// --- 1b. Standalone RouteWhiteboard inline edit Esc cancel + tool Esc ---
	fx.app.OpenWhiteboard(wb.ID)
	tt.Frame()
	tt.Frame()
	standaloneCV, ok := fx.app.wbHandle.(*whiteboard.Canvas)
	if !ok || standaloneCV == nil {
		t.Fatalf("expected *whiteboard.Canvas handle for standalone whiteboard, got %T", fx.app.wbHandle)
	}
	tt.Key(0, ui.KeyR)
	tt.Frame()
	if standaloneCV.ActiveTool() != whiteboard.ToolRect {
		t.Fatalf("expected ToolRect on Standalone RouteWhiteboard, got %s", standaloneCV.ActiveTool())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if standaloneCV.ActiveTool() != whiteboard.ToolSelect {
		t.Fatalf("expected Esc on Standalone RouteWhiteboard to return to ToolSelect, got %s", standaloneCV.ActiveTool())
	}
	// Standalone inline text edit on ToolText -> type -> Esc cancels and removes new empty text node!
	beforeStandaloneElems := len(standaloneCV.Scene().Elements)
	tt.Key(0, ui.KeyT)
	tt.Frame()
	tt.ClickAt(720, 420)
	tt.Frame()
	tt.Frame()
	tt.Type("Cancel Me")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(standaloneCV.Scene().Elements) != beforeStandaloneElems {
		t.Fatalf("expected Esc on Standalone RouteWhiteboard new text edit to cancel & clean up; count=%d want %d", len(standaloneCV.Scene().Elements), beforeStandaloneElems)
	}

	// --- 2. Load error in Shell wires OnError -> ToastError and shows Retry banner ---
	fx.app.OpenWhiteboard("wb-nonexistent-issue52")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Unable to load canvas") || !tt.HasText("Retry") {
		t.Fatalf("expected inline load error banner for missing whiteboard in Shell; texts=%v", tt.Texts())
	}
	foundErrToast := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Failed to load canvas") {
			foundErrToast = true
			break
		}
	}
	if !foundErrToast {
		t.Fatalf("expected ToastError 'Failed to load canvas' wired via OnError in Shell; texts=%v", tt.Texts())
	}
}

// TestSidebarCrossTypeNoteToWhiteboardSwitchHasNoStaleCanvasError reproduces clicking a
// Whiteboard row in the Sidebar while viewing a Note (such as "Welcome to Mote") and
// verifies that MainView refreshes its navigation target mid-frame so the Note ID is
// NEVER passed to the Whiteboard loader (no spurious "Failed to load canvas" error toast).
func TestSidebarCrossTypeNoteToWhiteboardSwitchHasNoStaleCanvasError(t *testing.T) {
	ctx := context.Background()
	fx := newShellFixture(t)
	defer fx.cleanup()

	if _, err := fx.ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenNote(noteops.DemoNoteWelcomeID)
	tt := ui.NewTesterWith(fx.app.MainView, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()
	tt.Frame()

	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != noteops.DemoNoteWelcomeID {
		t.Fatalf("expected initial route on DemoNoteWelcomeID, got route=%v target=%+v",
			fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}

	// Click "System Architecture" in the sidebar to switch Note -> Whiteboard mid-frame.
	if err := tt.Click("System Architecture"); err != nil {
		t.Fatalf("Click('System Architecture') failed: %v (texts=%v)", err, tt.Texts())
	}
	for frame := 0; frame < 3; frame++ {
		tt.Frame()
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, "Failed to load canvas") || strings.Contains(txt, "not found: whiteboard") {
				t.Fatalf("frame %d rendered spurious stale-target canvas error: %q (texts=%v)", frame, txt, tt.Texts())
			}
		}
	}
	if fx.app.CurrentRoute() != RouteWhiteboard || fx.app.CurrentTarget().ID != noteops.DemoWhiteboardArchID {
		t.Fatalf("expected RouteWhiteboard(%s), got route=%v target=%+v",
			noteops.DemoWhiteboardArchID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}

	// Switch back Whiteboard -> Note via sidebar and verify clean transition as well.
	if err := tt.Click("Welcome to Mote"); err != nil {
		t.Fatalf("Click('Welcome to Mote') failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != noteops.DemoNoteWelcomeID {
		t.Fatalf("expected RouteNote(%s), got route=%v target=%+v",
			noteops.DemoNoteWelcomeID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
}

func TestWhiteboardHiddenSpaceNoteIsolation(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	pubNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Public Roadmap"})
	if err != nil {
		t.Fatalf("CreateNote pub: %v", err)
	}
	hidNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Private Vault Note", Hidden: true})
	if err != nil {
		t.Fatalf("CreateNote hid: %v", err)
	}
	hidWB, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Secret Canvas", Hidden: true})
	if err != nil {
		t.Fatalf("CreateWhiteboard hid: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	fx.app.route = RouteHidden
	fx.app.wbID = hidWB.ID
	deps := fx.app.buildWhiteboardDeps()

	listed := deps.ListNotes()
	foundHid, foundPub := false, false
	for _, n := range listed {
		if n.ID == hidNote.ID {
			foundHid = true
		}
		if n.ID == pubNote.ID {
			foundPub = true
		}
	}
	if !foundHid || foundPub {
		t.Fatalf("expected hidden canvas ListNotes to contain only hidden notes (foundHid=%v foundPub=%v)", foundHid, foundPub)
	}

	created, err := deps.CreateNoteForAttach("Hidden Attached Card", nil)
	if err != nil {
		t.Fatalf("CreateNoteForAttach in hidden canvas: %v", err)
	}
	if !created.EffectiveHidden && !created.Hidden {
		t.Fatalf("expected note created inside hidden canvas to be hidden, got %+v", created)
	}
	for _, pub := range fx.st.Snapshot().Notes {
		if pub.ID == created.ID {
			t.Fatalf("newly attached hidden canvas note leaked into foreground snapshot.Notes")
		}
	}
}
