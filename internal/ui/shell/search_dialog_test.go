package shell

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestCommandPaletteModalKeyboardNavigationScrollAndToggleClose(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Seed enough notes so the search results list genuinely overflows MaxHeight(360).
	for i := 1; i <= 18; i++ {
		if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: fmt.Sprintf("Scrollable Item %02d", i),
		}); err != nil {
			t.Fatalf("CreateNote %d: %v", i, err)
		}
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Open Command Palette via ⌘K and verify updated placeholder.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected ⌘K to open Command Palette")
	}
	if !tt.HasText("Search notes, #tags, or > commands…") {
		t.Fatalf("expected updated search placeholder mentioning #tags and > commands, texts=%v", tt.Texts())
	}

	// Filter to the 18 seeded notes so we have a deterministic 18-item scrollable list.
	fx.app.searchQuery = "Scrollable Item"
	tt.Frame()
	tt.Frame()

	items := fx.app.buildSearchItems(fx.st.Snapshot(), fx.st.Prefs())
	if len(items) < 18 {
		t.Fatalf("expected >= 18 matched items for scroll test, got %d", len(items))
	}
	if fx.app.searchIndex != 0 {
		t.Fatalf("expected initial searchIndex=0, got %d", fx.app.searchIndex)
	}

	// 2. Press ↓ inside .Modal() -> searchIndex must advance and scroll container must scroll down!
	for step := 1; step <= 14; step++ {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if fx.app.searchIndex != step {
			t.Fatalf("after %d KeyDown presses inside .Modal(), searchIndex=%d, want %d", step, fx.app.searchIndex, step)
		}
	}
	tt.Frame()
	if fx.app.searchScroll.Y <= 0 {
		t.Fatalf("expected search-results-scroll to scroll selected item into view (Y > 0), got Y=%v", fx.app.searchScroll.Y)
	}

	// 3. Press ↑ inside .Modal() -> searchIndex must decrement cleanly!
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if fx.app.searchIndex != 13 {
		t.Fatalf("expected KeyUp inside .Modal() to move searchIndex to 13, got %d", fx.app.searchIndex)
	}

	// Wrap from last item back to index 0 -> scroll container returns to top!
	fx.app.searchIndex = len(items) - 1
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Frame()
	if fx.app.searchIndex != 0 {
		t.Fatalf("expected KeyDown from last item to wrap to 0, got %d", fx.app.searchIndex)
	}
	if fx.app.searchScroll.Y != 0 {
		t.Fatalf("expected wrapping back to index 0 to scroll top into view (Y=0), got Y=%v", fx.app.searchScroll.Y)
	}

	// 4. Second press of ⌘K inside .Modal() toggles Command Palette closed!
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if fx.app.CommandSearchOpen() {
		t.Fatal("expected second ⌘K inside .Modal() to toggle Command Palette closed")
	}

	// 5. ⌘J opens and second press of ⌘J toggles Command Palette closed!
	tt.Key(ui.Cmd, ui.KeyJ)
	tt.Frame()
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected ⌘J to open Command Palette")
	}
	tt.Key(ui.Cmd, ui.KeyJ)
	tt.Frame()
	if fx.app.CommandSearchOpen() {
		t.Fatal("expected second ⌘J inside .Modal() to toggle Command Palette closed")
	}

	// 6. ⌘/ opens Shortcuts dialog and second press of ⌘/ toggles it closed!
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	tt.Frame()
	if !fx.app.shortcutsOpen {
		t.Fatal("expected ⌘/ to open Shortcuts dialog")
	}
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if fx.app.shortcutsOpen {
		t.Fatal("expected second ⌘/ to toggle Shortcuts dialog closed")
	}
}

func TestCommandPaletteCollectionsSearchRecentAndDefaultDBFilter(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name: "Engineering Roadmap",
	})
	if err != nil {
		t.Fatalf("CreateDatabase Engineering Roadmap: %v", err)
	}
	deletedCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name: "Deleted Roadmap",
	})
	if err != nil {
		t.Fatalf("CreateDatabase Deleted Roadmap: %v", err)
	}
	if _, err := fx.ops.DeleteDatabaseByID(ctx, deletedCol.ID, false); err != nil {
		t.Fatalf("DeleteDatabaseByID: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	// 1. Unit check: buildSearchItems excludes unnamed DefaultDatabaseID & deleted collections,
	// includes named Collection with icon="layers" in both search results and Recent items.
	snap := fx.st.Snapshot()
	snapWithDefault := snap
	snapWithDefault.Databases = append([]model.Database{
		{ID: model.DefaultDatabaseID, Name: ""},
	}, snap.Databases...)

	fx.app.searchQuery = "Roadmap"
	hits := fx.app.buildSearchItems(snapWithDefault, fx.st.Prefs())
	var colHit *searchItem
	for i := range hits {
		it := hits[i]
		if it.key == "col-"+model.DefaultDatabaseID {
			t.Fatalf("unnamed DefaultDatabaseID must not appear in search results: %+v", it)
		}
		if it.title == "Deleted Roadmap" {
			t.Fatalf("soft-deleted collection must not appear in search results: %+v", it)
		}
		if it.key == "col-"+col.ID {
			cp := it
			colHit = &cp
		}
	}
	if colHit == nil {
		t.Fatalf("expected named Collection 'Engineering Roadmap' in search results, got %+v", hits)
	}
	if colHit.section != "Collections" || colHit.icon != "layers" {
		t.Fatalf("expected section='Collections' icon='layers', got section=%q icon=%q", colHit.section, colHit.icon)
	}

	// Recent check with unnamed DefaultDatabaseID in RecentNoteIDs: must be skipped!
	fx.app.searchQuery = ""
	prefsWithDefault := fx.st.Prefs()
	prefsWithDefault.RecentNoteIDs = []string{"col:" + model.DefaultDatabaseID, "col:" + col.ID}
	recentHits := fx.app.buildSearchItems(snapWithDefault, prefsWithDefault)
	foundRecentCol := false
	for _, it := range recentHits {
		if it.key == "recent-col-"+model.DefaultDatabaseID {
			t.Fatalf("unnamed DefaultDatabaseID must not appear in Recent items: %+v", it)
		}
		if it.key == "recent-col-"+col.ID && it.section == "Recent" && it.icon == "layers" {
			foundRecentCol = true
		}
	}
	if !foundRecentCol {
		t.Fatalf("expected Collection 'Engineering Roadmap' in Recent items with icon='layers', got %+v", recentHits)
	}

	// 2. End-to-end UI flow: open ⌘K, search "Engineering Roadmap", press Enter -> opens Collection
	// and records it in Recent items!
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	fx.app.searchQuery = "Engineering Roadmap"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Collections") || !tt.HasText("Engineering Roadmap") {
		t.Fatalf("expected Collections section and Engineering Roadmap in palette UI, texts=%v", tt.Texts())
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if fx.app.CommandSearchOpen() {
		t.Fatal("expected Enter on Collection search hit to close Command Palette")
	}
	if fx.app.CurrentRoute() != RouteCollection || fx.app.CurrentTarget().ID != col.ID {
		t.Fatalf("expected Enter on Collection hit to navigate to RouteCollection(%s), got route=%v target=%+v",
			col.ID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}

	// Re-open ⌘K with empty query -> Engineering Roadmap now appears under Recent!
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Recent") || !tt.HasText("Engineering Roadmap") {
		t.Fatalf("expected recently opened Collection in Recent section of empty ⌘K, texts=%v", tt.Texts())
	}
}

func TestCommandPaletteZeroResultsEnterCreatesNoteAndErrorToasts(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Zero-results state: pressing Enter directly executes "New Note \"<query>\"".
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	tt.Type("Quantum Entanglement Notes")
	tt.Frame()
	tt.Frame()

	if !tt.HasText("No matching results") {
		t.Fatalf("expected zero-results state for unique query, texts=%v", tt.Texts())
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if fx.app.CommandSearchOpen() {
		t.Fatal("expected Enter on zero results to close Command Palette")
	}
	if fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected Enter on zero results to create and open a Note, got route=%v", fx.app.CurrentRoute())
	}
	if fx.app.noteTitle != "Quantum Entanglement Notes" {
		t.Fatalf("expected created note title 'Quantum Entanglement Notes', got %q", fx.app.noteTitle)
	}

	// 2. Failure handling: when NoteOps is unavailable, note/canvas creation surfaces ToastError.
	brokenSt := state.New(state.Deps{})
	defer brokenSt.Close()
	brokenApp := NewApp(brokenSt)
	defer brokenApp.Close()
	brokenApp.onboardingDismissed = true

	ttBroken := ui.NewTesterWith(brokenApp.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttBroken.Frame()

	brokenApp.OpenCommandSearch()
	brokenApp.searchQuery = "Will Fail Gracefully"
	ttBroken.Frame()
	ttBroken.Frame()

	ttBroken.Key(0, ui.KeyEnter)
	ttBroken.Frame()
	if !ttBroken.HasText("Failed to create note") {
		t.Fatalf("expected ToastError when zero-result note creation fails, texts=%v", ttBroken.Texts())
	}

	// Also verify New Canvas failure surfaces ToastError instead of failing silently.
	brokenApp.OpenCommandSearch()
	brokenApp.searchQuery = "Canvas Fail"
	ttBroken.Frame()
	ttBroken.Frame()
	if err := ttBroken.Click(`New Canvas "Canvas Fail"`); err != nil {
		t.Fatalf("click New Canvas button: %v (texts=%v)", err, ttBroken.Texts())
	}
	ttBroken.Frame()
	if !ttBroken.HasText("Failed to create canvas") {
		t.Fatalf("expected ToastError when zero-result canvas creation fails, texts=%v", ttBroken.Texts())
	}
}

func TestGlobalEscRoutingWhiteboardAndHomeDismissal(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Ensure root note exists on Home for card menu & batch selection tests.
	rootNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Home Esc Target",
	})
	if err != nil {
		t.Fatalf("CreateNote rootNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// --- 1. Standalone Whiteboard (RouteWhiteboard): Esc must NOT be swallowed by shell ---
	fx.app.OpenWhiteboard(fx.standaloneWBID)
	tt.Frame()
	tt.Frame()

	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("click Whiteboard Shapes dock button: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Ellipse") {
		t.Fatalf("expected Whiteboard Shapes popover open ('Ellipse'), texts=%v", tt.Texts())
	}

	// With no shell menus/modals open, Esc must flow straight to Whiteboard and close Shapes popover!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("Ellipse") {
		t.Fatalf("expected Esc on RouteWhiteboard to reach Whiteboard and close Shapes popover, texts=%v", tt.Texts())
	}

	// Layered Esc on RouteWhiteboard: open both Shapes popover AND shell DocMenu ->
	// 1st Esc closes shell DocMenu (keeping Shapes popover open); 2nd Esc passes through to Whiteboard!
	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("re-open Shapes popover: %v", err)
	}
	tt.Frame()
	fx.app.docMenuOpen = true
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.docMenuOpen {
		t.Fatal("expected 1st Esc on RouteWhiteboard to close open shell DocMenu")
	}
	if !tt.HasText("Ellipse") {
		t.Fatal("expected 1st Esc (consumed by shell DocMenu) to leave Whiteboard Shapes popover open")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("Ellipse") {
		t.Fatal("expected 2nd Esc on RouteWhiteboard to reach Whiteboard and close Shapes popover")
	}

	// Layered Esc with fading toast on RouteWhiteboard:
	// 1st Esc dismisses toast; immediate 2nd Esc (while toast still fades) reaches Whiteboard!
	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("open Shapes popover for toast test: %v", err)
	}
	fx.app.ToastInfo("Canvas notice")
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.HasText("Ellipse") {
		t.Fatal("expected 1st Esc to dismiss front toast first")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("Ellipse") {
		t.Fatal("expected immediate 2nd Esc after toast dismissal to reach Whiteboard without being swallowed")
	}

	// --- 2. Embedded Whiteboard Modal (wbModalOpen): Whiteboard receives Esc cleanly ---
	fx.app.OpenNote(fx.richNoteID)
	tt.Frame()
	fx.app.openWhiteboardModal(fx.standaloneWBID)
	tt.Frame()
	tt.Frame()

	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("click Shapes inside embedded Whiteboard modal: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Ellipse") {
		t.Fatalf("expected Shapes popover inside embedded Whiteboard modal, texts=%v", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.wbModalOpen {
		t.Fatal("expected Esc inside embedded Whiteboard modal to handle Whiteboard popover first without closing modal")
	}
	if tt.HasText("Ellipse") {
		t.Fatal("expected Esc inside embedded Whiteboard modal to close Whiteboard Shapes popover")
	}
	fx.app.closeWhiteboardModal()
	tt.Frame()

	// --- 3. Home card menu, closeAllMenus(), and Home batch-select Esc dismissal ---
	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()

	hs := fx.app.homeState()
	hs.cardMenuOpen = true
	hs.cardMenuKey = "note:" + rootNote.ID
	hs.sortMenuOpen = true
	if !fx.app.closeAllMenus() {
		t.Fatal("expected closeAllMenus() to report true when Home menus are open")
	}
	if hs.cardMenuOpen || hs.sortMenuOpen {
		t.Fatalf("expected closeAllMenus() to close Home menus, cardMenu=%v sortMenu=%v", hs.cardMenuOpen, hs.sortMenuOpen)
	}

	// Enter Home batch mode, select item, and also open Home card menu:
	// 1st Esc closes Home card menu (staying in batch mode); 2nd Esc exits batch mode & clears selection!
	hs.batchMode = true
	hs.toggleSelected("note:" + rootNote.ID)
	hs.cardMenuOpen = true
	hs.cardMenuKey = "note:" + rootNote.ID
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hs.cardMenuOpen {
		t.Fatal("expected 1st Esc on Home to close open Home card menu")
	}
	if !hs.batchMode || len(hs.selectedKeys) != 1 {
		t.Fatalf("expected 1st Esc to keep Home batch mode active while closing menu, batchMode=%v sel=%v", hs.batchMode, hs.selectedKeys)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hs.batchMode || len(hs.selectedKeys) != 0 {
		t.Fatalf("expected 2nd Esc on Home to exit batch mode and clear selection, batchMode=%v sel=%v", hs.batchMode, hs.selectedKeys)
	}

	// --- 4. Folder view batch mode also exits cleanly on Esc ---
	fx.app.OpenFolder(fx.rootFolderID)
	tt.Frame()
	hs.batchMode = true
	hs.toggleSelected("note:" + fx.otherNoteID)
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hs.batchMode || len(hs.selectedKeys) != 0 {
		t.Fatalf("expected Esc on RouteFolder to exit batch mode cleanly, batchMode=%v sel=%v", hs.batchMode, hs.selectedKeys)
	}
}

func TestMainWindowCmdNAlwaysNoteCmdSScopedAndImportErrorToast(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Tasks Collection"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	colRow, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Task Item",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatalf("CreateNote in Collection: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// --- 1. ⌘N ALWAYS creates a Note, even when LastCreatedKind & QuickCreateDefault are Whiteboard! ---
	fx.app.CreateWhiteboardAndOpen(nil)
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.QuickCreateDefault = state.QuickCreateWhiteboard
		p.LastCreatedKind = state.QuickCreateWhiteboard
	})
	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()

	notesBefore := len(fx.st.Snapshot().Notes)
	wbsBefore := len(fx.st.Snapshot().Whiteboards)

	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	tt.Frame()

	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().Kind != state.NavNote {
		t.Fatalf("expected ⌘N to always create and open a Note, got route=%v target=%+v",
			fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
	if len(fx.st.Snapshot().Notes) != notesBefore+1 || len(fx.st.Snapshot().Whiteboards) != wbsBefore {
		t.Fatalf("expected ⌘N to create 1 Note and 0 Whiteboards, notes %d->%d wbs %d->%d",
			notesBefore, len(fx.st.Snapshot().Notes), wbsBefore, len(fx.st.Snapshot().Whiteboards))
	}

	// --- 2. ⌘S "Saved" toast is scoped strictly to editable routes ---
	clearToasts := func() {
		for fx.app.dismissFrontToast() {
		}
		tt.Frame()
	}

	// Home: ⌘S must be silent (no "Saved" toast).
	fx.app.OpenHome()
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if fx.app.hasDismissibleToast() || tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteHome must NOT show a 'Saved' toast, texts=%v", tt.Texts())
	}

	// Folder: ⌘S must be silent.
	fx.app.OpenFolder(fx.rootFolderID)
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if fx.app.hasDismissibleToast() || tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteFolder must NOT show a 'Saved' toast, texts=%v", tt.Texts())
	}

	// Settings: ⌘S must be silent.
	fx.app.OpenSettings()
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if fx.app.hasDismissibleToast() || tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteSettings must NOT show a 'Saved' toast, texts=%v", tt.Texts())
	}
	fx.app.CloseSettings()

	// Collection (no side-peek / template editor open): ⌘S must be silent.
	fx.app.OpenCollection(col.ID)
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if fx.app.hasDismissibleToast() || tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteCollection without side-peek/template editor must NOT show a 'Saved' toast, texts=%v", tt.Texts())
	}

	// Collection with Side-Peek open: ⌘S MUST flush and show "Saved"!
	fx.app.openCollectionSidePeek(colRow.ID, false)
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if !tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteCollection with Side-Peek open must show 'Saved' toast, texts=%v", tt.Texts())
	}
	fx.app.closeCollectionDialogsOrPeek()

	// Note: ⌘S MUST flush and show "Saved"!
	fx.app.OpenNote(fx.richNoteID)
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if !tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteNote must show 'Saved' toast, texts=%v", tt.Texts())
	}

	// Whiteboard: ⌘S MUST flush and show "Saved"!
	fx.app.OpenWhiteboard(fx.standaloneWBID)
	clearToasts()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if !tt.HasText("Saved") {
		t.Fatalf("⌘S on RouteWhiteboard must show 'Saved' toast, texts=%v", tt.Texts())
	}

	// --- 3. TriggerImport error shows ToastError instead of opening Settings ---
	fx.app.OpenHome()
	clearToasts()
	fx.app.SetOpenImportFilesFunc(func() ([]ImportFile, error) {
		return nil, errors.New("picker denied")
	})
	fx.app.TriggerImport()
	tt.Frame()
	if fx.app.CurrentRoute() == RouteSettings {
		t.Fatal("TriggerImport error must NOT silently open Settings")
	}
	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "Failed to select import files") || !strings.Contains(joined, "picker denied") {
		t.Fatalf("expected ToastError from TriggerImport failure, texts=%v", tt.Texts())
	}
}

func TestCommandPaletteWave1To3GroupingCopyIconsAndHints(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Spec Registry"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	subParent, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Empty Tree"})
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	if _, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Leaf Only", ParentID: &subParent.ID}); err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	if _, err := fx.ops.CreateTemplate(ctx, noteops.CreateTemplateInput{Name: "Weekly Sync", Content: "## Notes"}); err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Tagged Spec", Tags: []string{"roadmap"}}); err != nil {
		t.Fatalf("CreateNote tagged: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	snap := fx.st.Snapshot()
	prefs := fx.st.Prefs()

	// 1. Empty state groups actions under Create, Templates, Navigate, Actions (no flat "Quick actions").
	fx.app.searchQuery = ""
	emptyItems, _ := fx.app.buildSearchItemsWithMeta(snap, prefs)
	seenSec := make(map[string]bool)
	byKey := make(map[string]searchItem, len(emptyItems))
	for _, it := range emptyItems {
		if it.section == "Quick actions" {
			t.Fatalf("expected flat 'Quick actions' replaced with grouped sections, got %+v", it)
		}
		seenSec[it.section] = true
		byKey[it.key] = it
	}
	for _, wantSec := range []string{"Create", "Templates", "Navigate", "Actions"} {
		if !seenSec[wantSec] {
			t.Fatalf("expected empty-state section %q, got %v", wantSec, seenSec)
		}
	}
	if byKey["act-home"].title != "Go to Workspace" {
		t.Fatalf("expected 'Go to Workspace' when no pinned Home note, got %q", byKey["act-home"].title)
	}
	if byKey["act-import-folder"].icon != "folder-open" || strings.Contains(strings.ToLower(byKey["act-import-folder"].subtitle), "recursively") {
		t.Fatalf("unexpected import folder item: %+v", byKey["act-import-folder"])
	}
	if strings.Contains(byKey["act-import-files"].subtitle, ".markdown") {
		t.Fatalf("expected jargon-free import files subtitle, got %q", byKey["act-import-files"].subtitle)
	}
	if !byKey["act-new-note"].isCommand || byKey["act-home"].isCommand {
		t.Fatalf("expected command flag true on Create and false on Navigate")
	}

	// Pinning a Home note switches "Go to Workspace" -> "Go to Home".
	prefsWithHome := prefs
	prefsWithHome.HomeNoteID = fx.richNoteID
	withHomeItems, _ := fx.app.cachedSearchItems(snap, prefsWithHome)
	for _, it := range withHomeItems {
		if it.key == "act-home" && it.title != "Go to Home" {
			t.Fatalf("expected 'Go to Home' when HomeNoteID is pinned, got %q", it.title)
		}
	}

	// 2. Collection subtitle uses "records" and folder-only subtitle uses "1 folder".
	fx.app.searchQuery = "Spec Registry"
	colHits := fx.app.buildSearchItems(snap, prefs)
	foundCol := false
	for _, it := range colHits {
		if it.key == "col-"+col.ID {
			foundCol = true
			if it.subtitle != "0 records" {
				t.Fatalf("expected '0 records' subtitle for empty collection, got %q", it.subtitle)
			}
		}
	}
	if !foundCol {
		t.Fatalf("expected collection hit for Spec Registry")
	}

	fx.app.searchQuery = "Empty Tree"
	fHits := fx.app.buildSearchItems(snap, prefs)
	foundFolder := false
	for _, it := range fHits {
		if it.key == "folder-"+subParent.ID {
			foundFolder = true
			if it.subtitle != "1 folder" {
				t.Fatalf("expected '1 folder' subtitle for subfolder-only folder, got %q", it.subtitle)
			}
		}
	}
	if !foundFolder {
		t.Fatalf("expected folder hit for Empty Tree")
	}

	// 3. Edit template uses "template" icon (not "pencil"), and tag omits redundant leading "#".
	fx.app.searchQuery = "Weekly Sync"
	tplHits := fx.app.buildSearchItems(snap, prefs)
	foundEditTpl := false
	for _, it := range tplHits {
		if strings.HasPrefix(it.key, "edit-ntpl-") {
			foundEditTpl = true
			if it.icon != "template" {
				t.Fatalf("expected 'template' icon on edit template hit, got %q", it.icon)
			}
		}
	}
	if !foundEditTpl {
		t.Fatalf("expected edit-ntpl hit for Weekly Sync, got %+v", tplHits)
	}

	fx.app.searchQuery = "#roadmap"
	tagHits := fx.app.buildSearchItems(snap, prefs)
	foundTag := false
	for _, it := range tagHits {
		if it.key == "tag-roadmap" {
			foundTag = true
			if it.title != "roadmap" || it.icon != "hash" {
				t.Fatalf("expected tag title 'roadmap' with 'hash' icon, got %+v", it)
			}
		}
	}
	if !foundTag {
		t.Fatalf("expected tag-roadmap hit, got %+v", tagHits)
	}

	// 4. Footer shows "Navigate" + contextual "Run" for commands vs "Open" for documents.
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	fx.app.OpenCommandSearch()
	fx.app.searchQuery = "Toggle Dark"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Navigate") || !tt.HasText("Run") {
		t.Fatalf("expected 'Navigate' and contextual 'Run' hint on command row; texts=%v", tt.Texts())
	}
	fx.app.searchQuery = "Tagged Spec"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Open") {
		t.Fatalf("expected contextual 'Open' hint on document row; texts=%v", tt.Texts())
	}

	// 5. Unmatched query in a >8-note workspace must NOT falsely show a truncation cue
	// when no result section actually hit its match cap.
	for i := 0; i < 10; i++ {
		_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: fmt.Sprintf("Extra Note %d", i)})
	}
	_ = fx.st.Refresh(ctx)
	fx.app.searchQuery = "zzzzunmatchedquery"
	_, trunc := fx.app.buildSearchItemsWithMeta(fx.st.Snapshot(), fx.st.Prefs())
	if trunc {
		t.Fatal("expected truncated=false when zero results matched despite >8 workspace notes")
	}
}
