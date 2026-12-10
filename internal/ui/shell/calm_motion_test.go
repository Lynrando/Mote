package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

func settleMotion(tt *ui.Tester, d time.Duration) {
	const step = 25 * time.Millisecond
	for elapsed := time.Duration(0); elapsed < d; elapsed += step {
		tt.Advance(step)
		tt.Frame()
	}
}

func TestCalmMotionOnboardingStepAndImmediateInput(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.ReplayOnboarding()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	if fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected Onboarding Step 1, got %d", fx.app.OnboardingStep())
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle at rest on settled Onboarding Step 1")
	}

	// Click "Next ↵" -> Step 2 enters with directional crossfade + progress indicator transition.
	if err := tt.Click("Next " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("Click Next: %v", err)
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Onboarding Step 2 immediately, got %d", fx.app.OnboardingStep())
	}
	if !tt.FramePending() {
		t.Fatalf("expected Onboarding Step 2 transition to be in flight at t=40ms")
	}

	// Verify non-blocking input mid-transition: clicking "Back" at t=40ms works immediately without lockout!
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("Click Back mid-transition: %v", err)
	}
	if fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected Back click during enter transition to take effect immediately, got step %d", fx.app.OnboardingStep())
	}

	// Settle cleanly -> 0 FPS idle redraws.
	settleMotion(tt, 400*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle once Onboarding transition settles")
	}
}

func TestCalmMotionSidebarFolderTreeAndNonBlockingDialogExit(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	folder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	fid := folder.ID
	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Motion Spec",
		Content:  "Calm transitions",
		FolderID: &fid,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Motion Spec 2",
		Content:  "Second nested item",
		FolderID: &fid,
	}); err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	siblingBelow, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Below Sibling",
		Content: "Root sibling below folder",
	})
	if err != nil {
		t.Fatalf("CreateNote sibling: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenHome()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 500*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle on settled Home shell")
	}

	openBtnBefore, ok := tt.Find("Collapse sidebar")
	if !ok {
		t.Fatalf("expected Collapse sidebar button visible")
	}
	_ = openBtnBefore
	sibClosed, ok := tt.Find(siblingBelow.Title)
	if !ok {
		t.Fatalf("expected sibling %q visible below folder", siblingBelow.Title)
	}

	// 1. Expand folder subtree -> pre-layout height glides smoothly so sibling below moves
	// progressively rather than teleporting on frame 0!
	if err := tt.Click("Toggle folder"); err != nil {
		t.Fatalf("Click Toggle folder: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	sibMidOpen, ok := tt.Find(siblingBelow.Title)
	if !ok {
		t.Fatalf("expected sibling %q visible mid-expand", siblingBelow.Title)
	}
	if !tt.FramePending() {
		t.Fatalf("expected folder chevron & subtree disclosure animation in flight at t=50ms")
	}
	settleMotion(tt, 900*time.Millisecond)
	sibOpen, ok := tt.Find(siblingBelow.Title)
	if !ok {
		t.Fatalf("expected sibling %q visible after expand", siblingBelow.Title)
	}
	if !(sibClosed.Y < sibMidOpen.Y && sibMidOpen.Y < sibOpen.Y) {
		t.Fatalf("expected sibling below folder to glide smoothly on expand (closed=%.1f mid=%.1f open=%.1f)", sibClosed.Y, sibMidOpen.Y, sibOpen.Y)
	}
	if !tt.HasText(note.Title) {
		t.Fatalf("expected nested note %q visible after folder expand", note.Title)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after folder disclosure settles")
	}

	// 1b. Collapse folder subtree -> sibling below glides smoothly back UP without teleporting over ghosts!
	if err := tt.Click("Toggle folder"); err != nil {
		t.Fatalf("Click Toggle folder (close): %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	sibMidClose, ok := tt.Find(siblingBelow.Title)
	if !ok {
		t.Fatalf("expected sibling %q visible mid-collapse", siblingBelow.Title)
	}
	settleMotion(tt, 400*time.Millisecond)
	sibClosedAgain, ok := tt.Find(siblingBelow.Title)
	if !ok {
		t.Fatalf("expected sibling %q visible after collapse", siblingBelow.Title)
	}
	if !(sibOpen.Y > sibMidClose.Y && sibMidClose.Y > sibClosedAgain.Y) {
		t.Fatalf("expected sibling below folder to glide smoothly on collapse (open=%.1f mid=%.1f closed=%.1f)", sibOpen.Y, sibMidClose.Y, sibClosedAgain.Y)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after folder collapse settles")
	}

	// 2. Collapse Sidebar (⌘\) -> smooth panel collapse & workspace width interpolation.
	settingsBefore, ok := tt.Find("Settings")
	if !ok {
		t.Fatalf("expected Settings button in sidebar")
	}
	_ = settingsBefore
	searchBtnExpanded, ok := tt.Find("Search (⌘K)")
	if !ok {
		// Fallback to CommandSearchOpen check via workspace header element.
		searchBtnExpanded = ui.Rect{X: 240}
	}

	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected sidebar collapse panel animation in flight at t=50ms")
	}
	settleMotion(tt, 650*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after sidebar collapse settles")
	}
	_ = searchBtnExpanded

	// Expand sidebar back and settle.
	fx.app.ToggleSidebar()
	tt.Frame()
	settleMotion(tt, 650*time.Millisecond)

	// 3. Open Command Search (⌘K) -> verify enter transition AND immediate typing without lockout.
	fx.app.OpenCommandSearch()
	tt.Frame()
	tt.Advance(30 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected search dialog scrim/card enter animation in flight at t=30ms")
	}
	tt.Type("Motion")
	tt.Frame()
	if fx.app.searchQuery != "Motion" {
		t.Fatalf("expected immediate typing during dialog enter animation, got %q", fx.app.searchQuery)
	}

	// Dismiss ⌘K via Escape -> while exit ghost fades out (t=25ms), clicking underlying "Settings"
	// in the sidebar MUST pass straight through without being blocked by the exiting overlay!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(25 * time.Millisecond)
	tt.Frame()
	if fx.app.CommandSearchOpen() {
		t.Fatalf("expected search dialog closed after Escape")
	}
	if !tt.FramePending() {
		t.Fatalf("expected search dialog exit ghost animation still fading at t=25ms")
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("Click underlying Settings button while dialog exits: %v", err)
	}
	if !fx.app.SettingsOpen() {
		t.Fatalf("expected click through exiting dialog ghost to open Settings immediately")
	}
	settleMotion(tt, 400*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle once Settings route and dialog exit settle")
	}
}

func TestCalmMotionDrawersSidePeekWidthAndBatchBar(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "Roadmap",
		Template:       "instant",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Milestone 1",
		Content:    "Ship calm motion",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote record: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 500*time.Millisecond)

	// 1. Select a row -> floating Collection Batch Bar enters smoothly from bottom.
	fx.app.colState().selectedRows[rec.ID] = true
	fx.st.Invalidate()
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected Collection floating batch bar enter animation in flight at t=40ms")
	}
	settleMotion(tt, 550*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Collection batch bar settles")
	}
	clear(fx.app.colState().selectedRows)
	fx.st.Invalidate()
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)

	// 2. Open Side-Peek Drawer -> slides horizontally from right edge; toggling "Details" smoothly animates width 520 -> 684!
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected Side-Peek drawer slide-in animation in flight at t=50ms")
	}
	settleMotion(tt, 950*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Side-Peek drawer settles")
	}

	detailsBtnBefore, ok := tt.Find("Details")
	if !ok {
		t.Fatalf("expected Details button inside Side-Peek header")
	}
	peekTitleBefore, ok := tt.Find("Record title")
	if !ok {
		t.Fatalf("expected Record title input inside Side-Peek")
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("Click Details: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	detailsBtnMid, ok := tt.Find("Details")
	if !ok {
		t.Fatalf("expected Details button during width expansion")
	}
	peekTitleMid, ok := tt.Find("Record title")
	if !ok {
		t.Fatalf("expected Record title input during width expansion")
	}
	if !tt.FramePending() {
		t.Fatalf("expected Side-Peek width transition (520 -> 684) in flight at t=50ms")
	}
	settleMotion(tt, 950*time.Millisecond)
	detailsBtnAfter, _ := tt.Find("Details")
	peekTitleAfter, _ := tt.Find("Record title")

	// Trailing edge must stay flush at Right(10) on every intermediate frame (zero detachment!),
	// while the leading edge of Side-Peek glides progressively leftward (520 -> 684).
	if diff := detailsBtnMid.X - detailsBtnBefore.X; diff < -2 || diff > 2 {
		t.Fatalf("expected trailing header controls to stay flush with Right(10) mid-transition: beforeX=%.1f midX=%.1f afterX=%.1f",
			detailsBtnBefore.X, detailsBtnMid.X, detailsBtnAfter.X)
	}
	if !(peekTitleMid.X < peekTitleBefore.X && peekTitleAfter.X < peekTitleMid.X) {
		t.Fatalf("expected progressive leftward expansion on Side-Peek Details toggle: beforeX=%.1f midX=%.1f afterX=%.1f",
			peekTitleBefore.X, peekTitleMid.X, peekTitleAfter.X)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Side-Peek width expansion settles")
	}
}

func TestCalmMotionEditorSmoothJumpAndCanvasDiscreteZoom(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	docJSON := json.RawMessage(`{
		"type":"doc",
		"content":[
			{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Intro"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 1"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 2"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 3"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 4"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 5"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 6"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 7"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 8"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 9"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 10"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 11"}]},
			{"type":"paragraph","content":[{"type":"text","text":" spacer 12"}]},
			{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Deep Section"}]}
		]
	}`)
	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Long Doc",
		ContentJSON: docJSON,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "System Board"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenNote(note.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1100, 420, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)

	// 1. Trigger programmatic heading jump -> smooth scroll + target pulse.
	fx.app.noteEditor.ScrollToHeading("Deep Section")
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected smooth scroll-to-heading / pulse animation in flight at t=50ms")
	}
	settleMotion(tt, 1400*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle once heading scroll and highlight pulse complete")
	}

	// 2. Open Infinite Canvas -> discrete ZoomIn interpolates smoothly over ~160ms, while wheel snaps at 0ms!
	fx.app.OpenWhiteboard(wb.ID)
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)

	canvas, ok := fx.app.wbHandle.(*whiteboard.Canvas)
	if !ok {
		t.Fatalf("expected *whiteboard.Canvas handle")
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatalf("Click Zoom in: %v", err)
	}
	if canvas.ZoomPercent() != 120 {
		t.Fatalf("expected logical ZoomPercent() updated immediately to 120, got %d", canvas.ZoomPercent())
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected discrete Canvas ZoomIn viewport interpolation in flight at t=50ms")
	}
	settleMotion(tt, 300*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle once Canvas ZoomIn settles")
	}

	// Direct wheel pan must snap immediately at 0ms with zero trailing animation!
	// Move pointer onto the canvas first and settle any button hover-exit fade from ZoomIn.
	tt.Move(550, 220)
	settleMotion(tt, 150*time.Millisecond)
	tt.Scroll(550, 220, 0, 40)
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("expected direct wheel pan on Canvas to snap at 0ms without scheduling trailing animation")
	}
}

func TestCalmMotionReduceMotionSettlesOnFirstFrame(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Tasks",
		Template: "instant",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Item A",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Board A"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected route switch to settle on frame 0")
	}

	// Sidebar collapse settles on frame 0
	fx.app.ToggleSidebar()
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected sidebar collapse to settle on frame 0")
	}

	// Modal search dialog open & close settle on frame 0
	fx.app.OpenCommandSearch()
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected search dialog open to settle on frame 0")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected search dialog close to settle on frame 0")
	}

	// Side-Peek open + Details width toggle settle on frame 0
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected Side-Peek open to settle on frame 0")
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("Click Details: %v", err)
	}
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected Side-Peek width toggle to settle on frame 0")
	}

	// Canvas discrete ZoomIn settles on frame 0
	fx.app.OpenWhiteboard(wb.ID)
	tt.Frame()
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatalf("Click Zoom in: %v", err)
	}
	if tt.FramePending() {
		t.Fatalf("ReduceMotion=true: expected Canvas ZoomIn to settle on frame 0")
	}
}

func TestCalmMotionControlStabilityAndTransitions(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Pinned Home Note"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Roadmap",
		Template: "instant",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	recA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Task Alpha",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote recA: %v", err)
	}
	recB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Task Beta",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote recB: %v", err)
	}
	fx.app.SetHomeNote(note.ID)
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)

	// 1. Custom Home topbar switcher ("Home page" <-> "Workspace", shown when sidebar is collapsed)
	// animates smoothly and settles to 0 FPS, without the sliding white pill ever occluding / flickering "Home page"'s label mid-glide.
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = true })
	fx.app.OpenHome()
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	homeRect, ok := tt.Find("Home page")
	if !ok {
		t.Fatalf("expected Home page switcher button visible when sidebar is collapsed")
	}
	countInkPixels := func(r ui.Rect) int {
		img := tt.Image()
		b := img.Bounds()
		x0 := max(b.Min.X, int(r.X)+2)
		y0 := max(b.Min.Y, int(r.Y)+2)
		x1 := min(b.Max.X, int(r.X+r.W)-2)
		y1 := min(b.Max.Y, int(r.Y+r.H)-2)
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if int(px.R)+int(px.G)+int(px.B) < 600 {
					n++
				}
			}
		}
		return n
	}
	restInk := countInkPixels(homeRect)
	if restInk < 30 {
		t.Fatalf("expected Home page label ink pixels >= 30 at rest, got %d", restInk)
	}
	if err := tt.Click("Workspace"); err != nil {
		t.Fatalf("Click Workspace: %v", err)
	}
	for _, dt := range []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 30 * time.Millisecond} {
		tt.Advance(dt)
		tt.Frame()
		ink := countInkPixels(homeRect)
		if ink < restInk/3 {
			t.Fatalf("Home page label occluded/flickered mid-glide (ink=%d, rest=%d)", ink, restInk)
		}
	}
	if !tt.FramePending() {
		t.Fatalf("expected custom home segmented pill + view fade in flight at t=60ms")
	}
	settleMotion(tt, 950*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Workspace settles")
	}
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })
	fx.app.dismissFrontToast()
	settleMotion(tt, 400*time.Millisecond)

	// 2. Settings segmented tabs ("Appearance" -> "Sync & Data") glide smoothly and settle to 0 FPS.
	fx.app.OpenSettings()
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	if err := tt.Click("Sync & Data"); err != nil {
		t.Fatalf("Click Sync & Data tab: %v", err)
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatalf("expected Settings matched tab pill + stage fade in flight at t=40ms")
	}
	settleMotion(tt, 950*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after Settings Sync & Data tab settles")
	}

	// 3. Collection Side-Peek switching between records reuses stable drawer key and settles cleanly.
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	fx.app.openCollectionSidePeek(recA.ID, false)
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	fx.app.openCollectionSidePeek(recB.ID, false)
	tt.Frame()
	settleMotion(tt, 400*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after switching Side-Peek record")
	}
	if !tt.HasText("Task Beta") {
		t.Fatalf("expected switched Side-Peek record Task Beta to be visible")
	}
}

func TestRouteSwitchZeroBlankFrameAndWindowUndoFallback(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	f1, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Folder Alpha"})
	if err != nil {
		t.Fatalf("CreateFolder 1: %v", err)
	}
	f2, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Folder Beta"})
	if err != nil {
		t.Fatalf("CreateFolder 2: %v", err)
	}
	n1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Note Alpha",
		FolderID:    &f1.ID,
		ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Alpha body paragraph"}]}]}`),
	})
	if err != nil {
		t.Fatalf("CreateNote 1: %v", err)
	}
	n2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Note Beta",
		FolderID:    &f2.ID,
		ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Beta body paragraph"}]}]}`),
	})
	if err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1180, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 300*time.Millisecond)

	countCanvasInk := func() int {
		img := tt.Image()
		b := img.Bounds()
		// Inspect main content area to the right of sidebar and below topbar.
		x0, x1 := 320, b.Max.X-40
		y0, y1 := 80, min(b.Max.Y-40, 420)
		bg := img.RGBAAt(x1-2, y1-2)
		diff := 0
		for y := y0; y < y1; y += 2 {
			for x := x0; x < x1; x += 2 {
				px := img.RGBAAt(x, y)
				dr := int(px.R) - int(bg.R)
				dg := int(px.G) - int(bg.G)
				db := int(px.B) - int(bg.B)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				if dr+dg+db > 18 {
					diff++
				}
			}
		}
		return diff
	}

	// 1. Open Folder Alpha -> Folder Beta: Frame 0 must render non-blank content immediately (no opacity-0 flash).
	fx.app.OpenFolder(f1.ID)
	tt.Frame()
	if ink := countCanvasInk(); ink < 40 {
		t.Fatalf("Folder Alpha Frame 0 rendered blank/faded (ink=%d)", ink)
	}
	fx.app.OpenFolder(f2.ID)
	tt.Frame()
	if ink := countCanvasInk(); ink < 40 {
		t.Fatalf("Folder Beta Frame 0 rendered blank/faded (ink=%d)", ink)
	}

	// 2. Open Note Alpha -> Note Beta: Frame 0 must render non-blank content immediately.
	fx.app.OpenNote(n1.ID)
	tt.Frame()
	if ink := countCanvasInk(); ink < 40 {
		t.Fatalf("Note Alpha Frame 0 rendered blank/faded (ink=%d)", ink)
	}
	fx.app.OpenNote(n2.ID)
	tt.Frame()
	if ink := countCanvasInk(); ink < 40 {
		t.Fatalf("Note Beta Frame 0 rendered blank/faded (ink=%d)", ink)
	}
	settleMotion(tt, 300*time.Millisecond)

	// 3. Edit Note Beta, then blur text focus (click topbar empty space) and verify window-level Ctrl+Z / Ctrl+Shift+Z fallback!
	fx.app.noteEditor.Focus()
	tt.Frame()
	tt.Frame()
	tt.Type(" updated")
	tt.Frame()
	if !strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "updated") {
		t.Fatalf("expected typed text in Note Beta before blur, got %s", string(fx.app.noteEditor.GetDocumentJSON()))
	}

	// Click neutral non-text topbar area to drop text focus.
	tt.ClickAt(400, 12)
	tt.Frame()

	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "updated") {
		t.Fatalf("expected focus-less window Ctrl+Z fallback to undo editor body, got %s", string(fx.app.noteEditor.GetDocumentJSON()))
	}

	tt.Key(ui.Ctrl|ui.Shift, ui.KeyZ)
	tt.Frame()
	if !strings.Contains(string(fx.app.noteEditor.GetDocumentJSON()), "updated") {
		t.Fatalf("expected focus-less window Ctrl+Shift+Z fallback to redo editor body, got %s", string(fx.app.noteEditor.GetDocumentJSON()))
	}
}

func TestCalmMotionPreLayoutSidebarGlideAndZeroSnap(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Sidebar Glide Check",
		Content: "Smooth pre-layout sidebar transition.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenNote(note.ID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	settleMotion(tt, 450*time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle at rest")
	}

	// Track the workspace "Document title" input X (unique to the workspace, never matched by sidebar)
	// while collapsing and re-expanding the sidebar.
	docOpen, ok := tt.Access("Document title")
	if !ok {
		t.Fatalf("expected Document title visible while sidebar open")
	}

	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	docMidClose, ok := tt.Access("Document title")
	if !ok {
		t.Fatalf("expected Document title visible mid-collapse")
	}
	settleMotion(tt, 650*time.Millisecond)
	docClosed, ok := tt.Access("Document title")
	if !ok {
		t.Fatalf("expected Document title visible after collapse")
	}
	if !(docOpen.Bounds.X > docMidClose.Bounds.X && docMidClose.Bounds.X > docClosed.Bounds.X) {
		t.Fatalf("expected workspace prose X to glide monotonically on sidebar collapse (open=%.1f mid=%.1f closed=%.1f)", docOpen.Bounds.X, docMidClose.Bounds.X, docClosed.Bounds.X)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after sidebar collapse settles")
	}

	// Re-expand sidebar -> smooth monotonic glide back to docOpen.Bounds.X.
	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	docMidOpen, _ := tt.Access("Document title")
	settleMotion(tt, 650*time.Millisecond)
	docReopened, _ := tt.Access("Document title")
	if !(docClosed.Bounds.X < docMidOpen.Bounds.X && docMidOpen.Bounds.X < docReopened.Bounds.X) {
		t.Fatalf("expected workspace prose X to glide monotonically on sidebar expand (closed=%.1f mid=%.1f reopened=%.1f)", docClosed.Bounds.X, docMidOpen.Bounds.X, docReopened.Bounds.X)
	}
	if tt.FramePending() {
		t.Fatalf("expected 0 FPS idle after sidebar expand settles")
	}
}
