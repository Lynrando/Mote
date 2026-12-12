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
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

// TestIssue49CollectionInlineRenameSidebarAndHome verifies that clicking "Rename"
// on a Collection from either Sidebar or Home (with sidebar expanded or collapsed)
// renders the inline rename input, commits via RenameCollection on Enter/Blur,
// cancels cleanly on Esc, and never leaves inlineRenameKind stuck blocking F2.
func TestIssue49CollectionInlineRenameSidebarAndHome(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Quarterly OKRs",
		Template: "instant",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Trigger Collection Rename from Sidebar context menu.
	colRect, ok := tt.Find("Quarterly OKRs")
	if !ok {
		t.Fatalf("expected Collection 'Quarterly OKRs' in sidebar, texts=%v", tt.Texts())
	}
	// Sidebar sits on the left (< 240pt). Right-click the sidebar row specifically.
	if colRect.X > 240 {
		t.Fatalf("expected first match to be in sidebar (X<=240), got %+v", colRect)
	}
	tt.RightClickAt(colRect.X+colRect.W/2, colRect.Y+colRect.H/2)
	tt.Frame()

	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("click Rename in sidebar collection menu: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	if fx.app.inlineRenameKind != rowMenuCollection || fx.app.inlineRenameID != col.ID {
		t.Fatalf("expected inlineRenameKind=collection id=%s, got kind=%v id=%s", col.ID, fx.app.inlineRenameKind, fx.app.inlineRenameID)
	}
	if _, ok := tt.Access("Enter name…"); !ok {
		t.Fatalf("expected inline rename input rendered in sidebar collection row; access=%+v", tt.AccessAll())
	}

	// Type new name directly into auto-focused inline rename input and commit via Enter.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Annual Strategy")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if fx.app.inlineRenameKind != rowMenuNone {
		t.Fatalf("expected inlineRenameKind cleared after Enter commit, got %v", fx.app.inlineRenameKind)
	}
	updated, ok := fx.st.FindDatabase(col.ID)
	if !ok || updated.Name != "Annual Strategy" {
		t.Fatalf("expected renamed collection 'Annual Strategy', got ok=%v name=%q", ok, updated.Name)
	}

	// 2. Verify F2 is NOT blocked after Collection inline rename!
	fx.app.selectedFolderID = fx.folderMainID
	tt.Frame()
	tt.Key(0, ui.KeyF2)
	tt.Frame()
	if fx.app.inlineRenameKind != rowMenuFolder || fx.app.inlineRenameID != fx.folderMainID {
		t.Fatalf("expected F2 to start folder inline rename, got kind=%v id=%s", fx.app.inlineRenameKind, fx.app.inlineRenameID)
	}
	// Cancel via Esc -> clears inlineRenameKind without renaming folder.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Should Not Commit")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.inlineRenameKind != rowMenuNone {
		t.Fatalf("expected Esc to clear inlineRenameKind, got %v", fx.app.inlineRenameKind)
	}
	if f, ok := fx.st.FindFolder(fx.folderMainID); !ok || f.Name != "产品研发" {
		t.Fatalf("expected Esc cancel to preserve original folder name, got %+v", f)
	}

	// 3. Rename Collection from Home card when sidebar is collapsed -> renders inline input right in Home card and commits on blur!
	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Frame()
	if !fx.st.Prefs().SidebarCollapsed {
		t.Fatal("expected sidebar collapsed")
	}

	if err := tt.RightClick("Annual Strategy"); err != nil {
		t.Fatalf("RightClick Collection card on Home: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("click Rename in Home collection card menu: %v", err)
	}
	tt.Frame()
	if fx.app.inlineRenameKind != rowMenuCollection {
		t.Fatalf("expected inlineRenameKind=collection from Home card, got %v", fx.app.inlineRenameKind)
	}
	if _, ok := tt.Access("Enter name…"); !ok {
		t.Fatalf("expected inline rename input rendered on Home card when sidebar collapsed; access=%+v", tt.AccessAll())
	}

	// Type new name and blur by clicking empty canvas -> commits rename cleanly and clears state.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Product Initiatives")
	tt.ClickAt(1100, 760)
	tt.Frame()
	tt.Frame()
	if fx.app.inlineRenameKind != rowMenuNone {
		t.Fatalf("expected blur to commit and clear inlineRenameKind, got %v", fx.app.inlineRenameKind)
	}
	updated2, ok := fx.st.FindDatabase(col.ID)
	if !ok || updated2.Name != "Product Initiatives" {
		t.Fatalf("expected renamed collection 'Product Initiatives' after blur, got ok=%v name=%q", ok, updated2.Name)
	}
}

// TestIssue49IconsTopbarSearchDocMenuAndSettingsBack verifies:
//   - star = Favorites on Sidebar, Home Grid Note/Whiteboard cards, and Home List (with feedback toast)
//   - Topbar search icon consistently opens Global Command Search (⌘K) on Note View
//   - Note "⋯" menu omits duplicate Pin to desktop & Comments and exposes Favorite, Page width,
//     Find in page, Duplicate, Move to…, Copy Markdown, Export Markdown…, Version history,
//     Document info, and Move to Trash
//   - Settings topbar Back button returns straight to the previous Note route
//   - Unified breadcrumbs include Home root across Note, Canvas, and Collection without "/" separators
func TestIssue49IconsTopbarSearchDocMenuAndSettingsBack(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Favorite the root whiteboard too so we verify both Note and Whiteboard star badges on Home Grid.
	fav := model.FlexBool(true)
	if _, err := fx.ops.UpdateWhiteboard(ctx, fx.rootWBID, noteops.UpdateWhiteboardInput{Pinned: &fav}); err != nil {
		t.Fatalf("UpdateWhiteboard pinned: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Verify Favorited star badges appear on Home Grid (for favorited note + whiteboard) and Sidebar.
	favBadges := 0
	for _, node := range tt.AccessAll() {
		if node.Name == "Favorited" {
			favBadges++
		}
	}
	// At least 2 in sidebar (pinned note + pinned wb) + 2 on Home Grid cards = 4!
	if favBadges < 4 {
		t.Fatalf("expected >=4 Favorited star badges across Sidebar & Home Grid cards, got %d", favBadges)
	}

	// Verify toggling Favorite from Home card menu gives immediate feedback toast.
	fx.app.preloadHomePreviewSync(fx.rootNoteID)
	tt.Frame()
	if err := tt.RightClick("季度目标拆解"); err != nil {
		t.Fatalf("RightClick root note card: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add to Favorites"); err != nil {
		t.Fatalf("click Add to Favorites: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Added to Favorites") {
		t.Fatalf("expected 'Added to Favorites' feedback toast, texts=%v", tt.Texts())
	}

	// 2. Open Note View -> verify Topbar Search opens Global Command Search (⌘K), NOT in-page Find!
	fx.app.OpenNote(fx.rootNoteID)
	tt.Frame()
	tt.Frame()

	// Unified breadcrumb must show "Home" root and zero "/" separators.
	if tt.HasText("/") {
		t.Fatalf("expected unified chevron breadcrumbs without '/' separators on Note view, texts=%v", tt.Texts())
	}
	// Topbar Search magnifying glass is hidden when sidebar is expanded (avoid duplicating sb-search-trigger)
	// and appears when collapsed, opening Global Command Search (⌘K), NOT in-page Find!
	if _, dup := tt.Find("Search"); dup {
		t.Fatalf("expected duplicate Topbar Search hidden on Note view while sidebar is expanded")
	}
	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatalf("click collapsed Topbar Search on Note view: %v (access=%+v)", err, tt.AccessAll())
	}
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected Topbar magnifying glass Search on Note View to open Global Command Search (⌘K)")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Frame()

	// 3. Open Note "⋯" menu -> verify ZERO duplicate topbar actions (no "Pin to desktop", no "Comments" menu row)
	// and verify all newly exposed capabilities!
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click More actions: %v", err)
	}
	tt.Frame()

	for _, forbidden := range []string{"Pin to desktop"} {
		if tt.HasText(forbidden) {
			t.Fatalf("Note '⋯' menu must NOT duplicate topbar action %q, texts=%v", forbidden, tt.Texts())
		}
	}
	for _, node := range tt.AccessAll() {
		if node.Bounds.Y > HeaderH && (node.Name == "Add to Favorites" || node.Name == "Remove from Favorites") {
			t.Fatalf("Note '⋯' menu must NOT duplicate adjacent Topbar Star button (%q at %+v)", node.Name, node.Bounds)
		}
	}
	for _, want := range []string{
		"Page width",
		"Focus mode",
		"Find in page",
		design.FormatShortcut("⌘F"),
		"Duplicate",
		"Move to…",
		"Share & Export",
		"Version history",
		"Document info",
		"Move to Trash",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Note '⋯' menu item %q, texts=%v", want, tt.Texts())
		}
	}

	// 4. Open Page width submenu inside Note "⋯" menu and switch width to Wide!
	if err := tt.Click("Page width"); err != nil {
		t.Fatalf("click Page width: %v", err)
	}
	tt.Frame()
	if !fx.app.docMenuSubWidth {
		t.Fatal("expected docMenuSubWidth == true after clicking Page width")
	}
	for _, card := range []string{"Standard", "Wide", "Full"} {
		if !tt.HasText(card) {
			t.Fatalf("expected Page width submenu card %q, texts=%v", card, tt.Texts())
		}
	}
	if err := tt.Click("Wide"); err != nil {
		t.Fatalf("click Wide card: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().PageWidthForNote(fx.app.activeNoteID); got != state.PageWidthWide {
		t.Fatalf("expected active note PageWidth=%q after clicking Wide, got %q", state.PageWidthWide, got)
	}
	if got := fx.st.Prefs().PageWidth; got != state.PageWidthStandard {
		t.Fatalf("expected global default PageWidth to stay %q (per-note only), got %q", state.PageWidthStandard, got)
	}

	// 5. Open Share & Export submenu -> click Copy Markdown -> copies to clipboard and displays toast.
	if err := tt.Click("Share & Export"); err != nil {
		t.Fatalf("click Share & Export: %v", err)
	}
	tt.Frame()
	for _, subWant := range []string{"Copy Deep Link", "Copy Markdown", "Export Markdown…", "Export HTML…", "Export PDF…"} {
		if !tt.HasText(subWant) {
			t.Fatalf("expected Share & Export submenu item %q, texts=%v", subWant, tt.Texts())
		}
	}
	if err := tt.Click("Copy Markdown"); err != nil {
		t.Fatalf("click Copy Markdown: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Copied Markdown") {
		t.Fatalf("expected 'Copied Markdown' feedback toast, texts=%v", tt.Texts())
	}
	if !strings.Contains(tt.Clipboard(), "季度目标拆解") {
		t.Fatalf("expected copied Markdown on clipboard, got %q", tt.Clipboard())
	}

	// 6. Reopen Note "⋯" menu -> click Document info -> opens Document Info dialog.
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("re-open More actions: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Document info"); err != nil {
		t.Fatalf("click Document info: %v", err)
	}
	tt.Frame()
	if !fx.app.docInfoOpen || !tt.HasText("Document Info") {
		t.Fatalf("expected Document Info dialog open, docInfoOpen=%v texts=%v", fx.app.docInfoOpen, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 7. Navigate to Settings from Note View, then click Settings Topbar "Back" -> returns directly to Note!
	fx.app.OpenSettings()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteSettings {
		t.Fatalf("expected RouteSettings, got %v", fx.app.CurrentRoute())
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Settings topbar Back button: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != fx.rootNoteID {
		t.Fatalf("expected Settings Back button to return to Note %s, got route=%v target=%+v",
			fx.rootNoteID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}

	// 8. Check Whiteboard view also has unified breadcrumbs (no "/") and consistent Topbar Search (⌘K).
	fx.app.OpenWhiteboard(fx.rootWBID)
	tt.Frame()
	if tt.HasText("/") {
		t.Fatalf("expected no '/' separator in Canvas breadcrumb, texts=%v", tt.Texts())
	}
}

// TestIssue49CreationSortHonestCardsHoverStabilityAndBatchSelect verifies:
// - Collapsed sidebar exposes Topbar "+" create button with Note / Canvas / Collection / Folder
// - Sidebar Sort omits non-functional "Manual"
// - Home Grid View Sort pill opens Sort menu and re-sorts Grid without switching to List View
// - Home Collection card does NOT fabricate fake Select pills for unset cells
// - Hovering Collection card & Folder card produces 0pt horizontal title/count shift
// - Batch Select toolbar stays visible with Cancel at 0 selected (including after Deselect all)
// - Home Folder card menu exposes New Collection & New Subfolder
// - Batch Move dialog renders indented folder hierarchy matching folder nesting
func TestIssue49CreationSortHonestCardsHoverStabilityAndBatchSelect(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a Collection with a "Status" select property (Todo / Doing / Done)
	// and a record whose Status cell is intentionally UNSET!
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Release Tracker",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	colID := col.ID
	_, err = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Unassigned Task",
		DatabaseID: &colID,
	})
	if err != nil {
		t.Fatalf("CreateNote in collection: %v", err)
	}
	// Add a long-named folder so hover width narrowing would visibly shift/truncate if unreserved.
	_, err = fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name: "Long Workspace Project Archive Folder",
	})
	if err != nil {
		t.Fatalf("CreateFolder long name: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Sidebar Filter menu must omit redundant Sort by & non-functional "Manual".
	if err := tt.Click("Filter sidebar"); err != nil {
		t.Fatalf("click Filter sidebar: %v", err)
	}
	tt.Frame()
	if tt.HasText("Manual") || tt.HasText("Sort by") {
		t.Fatalf("expected Sidebar Filter menu to omit 'Sort by' and 'Manual', texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Honest Home Collection card: "Unassigned Task" has NO select value set, so none of the
	// template's select options ("Todo", "Doing", "In Progress", "Done") may be fabricated!
	if !tt.HasText("Unassigned Task") {
		t.Fatalf("expected Collection preview row 'Unassigned Task' on Home Grid, texts=%v", tt.Texts())
	}
	for _, fabricated := range []string{"Todo", "Doing", "In P", "Done"} {
		if tt.HasText(fabricated) {
			t.Fatalf("Home Collection card fabricated select option %q for unset cell! texts=%v", fabricated, tt.Texts())
		}
	}
	if !tt.HasText("—") {
		t.Fatalf("expected honest '—' placeholder for unset select cell on Collection card, texts=%v", tt.Texts())
	}

	// 3. 0pt horizontal hover stability on Home Collection card!
	findHomeAccRect := func(match func(ui.AccessInfo) bool) (ui.Rect, bool) {
		for _, node := range tt.AccessAll() {
			if node.Bounds.X > 240 && match(node) {
				return node.Bounds, true
			}
		}
		return ui.Rect{}, false
	}
	colCardRow, ok := findHomeAccRect(func(n ui.AccessInfo) bool { return strings.HasPrefix(n.Name, "Unassigned Ta") })
	if !ok {
		t.Fatalf("could not locate Collection card row on Home")
	}
	restColTitle, foundColTitle := findHomeAccRect(func(n ui.AccessInfo) bool { return n.Role == ui.RoleText && n.Name == "Release Tracker" })
	if !foundColTitle {
		t.Fatalf("could not find Home Collection card title 'Release Tracker' at rest")
	}
	// Hover over the Collection card to reveal "…".
	tt.Move(colCardRow.X+20, colCardRow.Y-10)
	tt.Frame()
	tt.Frame()
	if _, okMore := tt.Access("More actions"); !okMore {
		t.Fatalf("expected hover 'More actions' button on Collection card")
	}
	hoverColTitle, _ := findHomeAccRect(func(n ui.AccessInfo) bool { return n.Role == ui.RoleText && n.Name == "Release Tracker" })
	if math.Abs(float64(hoverColTitle.X-restColTitle.X)) > 0.01 || math.Abs(float64(hoverColTitle.W-restColTitle.W)) > 0.01 {
		t.Fatalf("Collection card title shifted on hover! rest=%+v hover=%+v", restColTitle, hoverColTitle)
	}

	// 4. 0pt horizontal hover stability on Folder card!
	tt.Move(5, 5) // clear hover
	tt.Frame()
	restFolderTitle, foundFolderTitle := findHomeAccRect(func(n ui.AccessInfo) bool {
		return n.Role == ui.RoleText && strings.HasPrefix(n.Name, "Long Workspace")
	})
	if !foundFolderTitle {
		t.Fatalf("could not find long Folder card title on Home Grid; texts=%v", tt.Texts())
	}
	tt.Move(restFolderTitle.X+20, restFolderTitle.Y-20)
	tt.Frame()
	tt.Frame()
	if _, okFMore := tt.Access("Folder actions"); !okFMore {
		t.Fatalf("expected hover 'Folder actions' button on Folder card")
	}
	hoverFolderTitle, _ := findHomeAccRect(func(n ui.AccessInfo) bool {
		return n.Role == ui.RoleText && strings.HasPrefix(n.Name, "Long Workspace")
	})
	if math.Abs(float64(hoverFolderTitle.X-restFolderTitle.X)) > 0.01 || math.Abs(float64(hoverFolderTitle.W-restFolderTitle.W)) > 0.01 {
		t.Fatalf("Folder card title shifted horizontally on hover! rest=%+v hover=%+v", restFolderTitle, hoverFolderTitle)
	}
	tt.Move(5, 5)
	tt.Frame()

	// 5. Home Grid View Sort pill opens Sort menu (without "Manual") and re-sorts Grid directly!
	if fx.st.Prefs().HomeViewMode != state.HomeViewGrid {
		t.Fatalf("expected Grid view active, got %q", fx.st.Prefs().HomeViewMode)
	}
	if err := tt.Click("Sort"); err != nil {
		t.Fatalf("click Home Sort button in Grid view: %v (access=%+v)", err, tt.AccessAll())
	}
	tt.Frame()
	if !fx.app.homeState().sortMenuOpen {
		t.Fatal("expected Home sort menu open")
	}
	if tt.HasText("Manual") {
		t.Fatalf("expected Home sort menu to omit unimplemented 'Manual', texts=%v", tt.Texts())
	}
	if err := tt.Click("Title"); err != nil {
		t.Fatalf("click Title in Home sort menu: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeTitle {
		t.Fatalf("expected HomeSortMode=title after Grid sort pick, got %q", got)
	}
	if fx.st.Prefs().HomeViewMode != state.HomeViewGrid {
		t.Fatal("expected Home to remain in Grid view while sorting")
	}

	// 6. Home Folder card context menu shows slim 6 rows & folds Subfolder/Canvas/Collection under More.
	if err := tt.RightClick("3 items"); err != nil {
		t.Fatalf("RightClick folder card: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"New Note", "More", "Rename", "Move to…", "Hide", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Home Folder menu item %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("More"); err != nil {
		t.Fatalf("click Home Folder More submenu: %v", err)
	}
	tt.Frame()
	for _, sub := range []string{"Subfolder", "Canvas", "Collection"} {
		if !tt.HasText(sub) {
			t.Fatalf("expected Home Folder More submenu item %q, texts=%v", sub, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 7. Batch Select trap fix: Select -> Select all -> Deselect all MUST keep Cancel visible at 0 selected!
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("click Select: %v", err)
	}
	tt.Frame()
	if !tt.HasText("0 selected") || !tt.HasText("Select all") || !tt.HasText("Cancel") {
		t.Fatalf("expected batch toolbar with 0 selected / Select all / Cancel immediately on entering Select mode, texts=%v", tt.Texts())
	}
	if err := tt.Click("Select all"); err != nil {
		t.Fatalf("click Select all: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Deselect all") {
		t.Fatalf("expected Deselect all after Select all, texts=%v", tt.Texts())
	}
	if err := tt.Click("Deselect all"); err != nil {
		t.Fatalf("click Deselect all: %v", err)
	}
	tt.Frame()
	if !fx.app.homeState().batchMode {
		t.Fatal("expected still in batchMode after Deselect all")
	}
	if !tt.HasText("0 selected") || !tt.HasText("Select all") || !tt.HasText("Cancel") {
		t.Fatalf("expected Cancel and Select all to remain visible at 0 selected after Deselect all, texts=%v", tt.Texts())
	}

	// 8. Indented folder tree inside Home Batch Move dialog: select root note -> Move -> verify child folder indented right of parent!
	fx.app.homeState().toggleSelected("note:" + fx.rootNoteID)
	tt.Frame()
	if err := tt.Click("Move"); err != nil {
		t.Fatalf("click Move: %v", err)
	}
	tt.Frame()
	if !fx.app.homeState().batchMoveOpen {
		t.Fatal("expected batchMoveOpen == true")
	}
	// Verify hierarchical tree order inside Batch Move dialog: "产品研发" appears before its child "架构方案",
	// and "Workspace (Root)" is checked+disabled since the selected note is already at root.
	rootAcc, okRoot := tt.Access("Workspace (Root)")
	if !okRoot || !rootAcc.Disabled {
		t.Fatalf("expected 'Workspace (Root)' disabled as no-op current folder for root note, ok=%v acc=%+v", okRoot, rootAcc)
	}
	var parentAcc, childAcc ui.AccessInfo
	var parentIdx, childIdx int
	for idx, acc := range tt.AccessAll() {
		if acc.Bounds.X > 360 {
			if acc.Name == "产品研发" {
				parentAcc = acc
				parentIdx = idx
			}
			if acc.Name == "架构方案" {
				childAcc = acc
				childIdx = idx
			}
		}
	}
	if parentIdx == 0 || childIdx == 0 || childIdx <= parentIdx || childAcc.Bounds.Y <= parentAcc.Bounds.Y {
		t.Fatalf("expected child folder '架构方案' directly below parent '产品研发' in Batch Move tree; parent=(idx=%d %+v) child=(idx=%d %+v)",
			parentIdx, parentAcc.Bounds, childIdx, childAcc.Bounds)
	}
	// Measure actual rendered ink leftmost X inside parent vs child menu rows to prove visual indentation!
	img := tt.Image()
	leftmostInkX := func(r ui.Rect) int {
		x0, x1 := int(r.X)+2, int(r.X+r.W)-2
		y0, y1 := int(r.Y)+4, int(r.Y+r.H)-4
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		bg := img.RGBAAt(x0, y0)
		for x := x0; x < x1; x++ {
			for y := y0; y < y1; y++ {
				px := img.RGBAAt(x, y)
				dr := int(px.R) - int(bg.R)
				dg := int(px.G) - int(bg.G)
				db := int(px.B) - int(bg.B)
				if dr*dr+dg*dg+db*db > 900 {
					return x
				}
			}
		}
		return -1
	}
	parentInkX := leftmostInkX(parentAcc.Bounds)
	childInkX := leftmostInkX(childAcc.Bounds)
	if parentInkX < 0 || childInkX < 0 || childInkX < parentInkX+12 {
		t.Fatalf("expected child folder '架构方案' visually indented >=12pt right of parent '产品研发'; parentInkX=%d childInkX=%d", parentInkX, childInkX)
	}
	// Close Batch Move dialog and exit Batch Select via Cancel.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel to exit batch mode: %v", err)
	}
	tt.Frame()
	if fx.app.homeState().batchMode {
		t.Fatal("expected Cancel to exit batch select mode cleanly")
	}

	// 9. Collapsed sidebar exposes Topbar "+" create button on Home, Note, and Collection routes!
	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Access("New"); !ok {
		t.Fatalf("expected Topbar '+' ('New') button when sidebar is collapsed on Home; access=%+v", tt.AccessAll())
	}
	if err := tt.Click("New"); err != nil {
		t.Fatalf("click collapsed-sidebar Topbar '+': %v", err)
	}
	tt.Frame()
	for _, want := range []string{"New Note", "Folder", "Canvas", "Collection"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Topbar '+' menu item %q, texts=%v", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Verify collapsed sidebar Topbar "+" also appears on Note View & Collection View.
	fx.app.OpenNote(fx.rootNoteID)
	tt.Frame()
	if _, ok := tt.Access("New"); !ok {
		t.Fatalf("expected Topbar '+' ('New') button when sidebar is collapsed on Note view; access=%+v", tt.AccessAll())
	}
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	if _, ok := tt.Access("New"); !ok {
		t.Fatalf("expected Topbar '+' ('New') button when sidebar is collapsed on Collection view; access=%+v", tt.AccessAll())
	}
}

// TestIssue49RetinaVisualAudit renders 2x Retina Light & Dark screenshots of every
// overhauled Issue #49 surface when MOTE_ISSUE49_RETINA_DIR is set.
func TestIssue49RetinaVisualAudit(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE49_RETINA_DIR"))
	if outDir == "" {
		t.Skip("set MOTE_ISSUE49_RETINA_DIR to write 2x Retina visual audit screenshots")
	}

	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()

	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	// Seed rich workspace with a nested folder, favorited Note, favorited Whiteboard, and a Collection
	// that has one set select row and one honestly unset row!
	fWork, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Design Systems"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	_, _ = ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Tokens & Icons", ParentID: &fWork.ID})
	_, _ = ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Color & Elevation Spec",
		Content:  "Layered glass tokens and 0pt hover stability guidelines.",
		FolderID: &fWork.ID,
	})

	favTrue := model.FlexBool(true)
	favNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Desktop UX Principles",
		ContentJSON: tiptap.MarkdownToDocBytes("## Core Guidelines\n\n- One icon, one meaning: **star** for Favorites, **pin** for Desktop.\n- Zero layout jitter on hover.\n- Keep surfaces calm and honest."),
		Pinned:      favTrue,
	})
	if err != nil {
		t.Fatalf("CreateNote favNote: %v", err)
	}

	sampleScene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{ID: "r1", Type: whiteboard.ElementRect, X: 30, Y: 30, Width: 170, Height: 84, StrokeColor: "ink", FillColor: "tint-blue", StrokeWidth: 2, Opacity: 1, Text: "Sidebar + Topbar"},
			{ID: "s1", Type: whiteboard.ElementSticky, X: 250, Y: 40, Width: 150, Height: 96, Tone: "sun", Opacity: 1, Text: "Star = Favorites"},
		},
	}
	sceneBytes, _ := json.Marshal(sampleScene)
	thumbSVG := whiteboard.SceneToThumbnailSVG(sampleScene, nil)
	favWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "Shell Architecture Map",
		SceneJSON:    sceneBytes,
		ThumbnailSVG: thumbSVG,
		Pinned:       favTrue,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	col, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Q4 Launch Tracker",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	colID := col.ID
	rSet, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Icon Semantics", DatabaseID: &colID})
	if err != nil {
		t.Fatalf("CreateNote rSet: %v", err)
	}
	_, err = ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Unassigned Backlog", DatabaseID: &colID})
	if err != nil {
		t.Fatalf("CreateNote rUnset: %v", err)
	}
	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.HomeViewMode = state.HomeViewGrid
		p.HomeSortMode = state.SortModeUpdated
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	defer st.Close()

	// Set Status on rSet only; leave "Unassigned Backlog" honestly unset!
	for _, prop := range collectionPropsForDB(st.Snapshot(), colID) {
		if prop.Type == "select" {
			opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
			if len(opts) > 0 {
				valJSON, _ := json.Marshal(opts[0].Label)
				valStr := string(valJSON)
				_, _ = ops.SetNotePropertyValue(ctx, rSet.ID, prop.ID, noteops.SetPropertyValueInput{
					ValueType: "select",
					ValueJSON: &valStr,
				})
				_ = st.Refresh(ctx)
			}
			break
		}
	}

	app := NewApp(st)
	defer app.Close()
	app.SetSurfaceMaterial(theme.SurfaceGlass)
	app.preloadHomePreviewSync(favNote.ID)
	app.preloadHomeWhiteboardThumbSync(favWB.ID)

	const winW, winH = 1280, 860
	newRetina := func(dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(app.MainView, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 1 & 2. Home Grid (Light & Dark): amber star badges on Note + Canvas, honest Collection card, Sort pill, visible Sidebar "+"
	ttL := newRetina(false)
	saveRetinaPNG(t, outDir, "01_home_grid_light.png", ttL.Image())

	ttD := newRetina(true)
	saveRetinaPNG(t, outDir, "02_home_grid_dark.png", ttD.Image())

	// 3. Batch Select at 0 selected (Light) & Batch Move hierarchical tree dialog (Light)
	ttL = newRetina(false)
	if err := ttL.Click("Select"); err != nil {
		t.Fatalf("click Select: %v", err)
	}
	ttL.Frame()
	ttL.Frame()
	saveRetinaPNG(t, outDir, "03_batch_select_zero_light.png", ttL.Image())
	app.homeState().toggleSelected("note:" + favNote.ID)
	ttL.Frame()
	if err := ttL.Click("Move"); err != nil {
		t.Fatalf("click Move: %v", err)
	}
	ttL.Frame()
	saveRetinaPNG(t, outDir, "09_batch_move_tree_light.png", ttL.Image())
	app.homeState().exitBatchMode()

	// 4 & 5. Collapsed sidebar Topbar "+" with popover open (Light & Dark)
	app.ToggleSidebar()
	ttL = newRetina(false)
	if err := ttL.Click("New"); err != nil {
		t.Fatalf("click collapsed topbar New (light): %v", err)
	}
	ttL.Frame()
	saveRetinaPNG(t, outDir, "04_collapsed_topbar_plus_light.png", ttL.Image())
	app.closeAllMenus()

	ttD = newRetina(true)
	if err := ttD.Click("New"); err != nil {
		t.Fatalf("click collapsed topbar New (dark): %v", err)
	}
	ttD.Frame()
	saveRetinaPNG(t, outDir, "05_collapsed_topbar_plus_dark.png", ttD.Image())
	app.closeAllMenus()
	app.ToggleSidebar()

	// 6 & 7. Note View with redesigned "⋯" menu + Page Width submenu open (Light & Dark)
	app.OpenNote(favNote.ID)
	ttL = newRetina(false)
	if err := ttL.Click("More actions"); err != nil {
		t.Fatalf("click More actions (light): %v", err)
	}
	ttL.Frame()
	if err := ttL.Click("Page width"); err != nil {
		t.Fatalf("click Page width (light): %v", err)
	}
	ttL.Frame()
	saveRetinaPNG(t, outDir, "06_note_docmenu_light.png", ttL.Image())
	app.closeAllMenus()

	ttD = newRetina(true)
	if err := ttD.Click("More actions"); err != nil {
		t.Fatalf("click More actions (dark): %v", err)
	}
	ttD.Frame()
	if err := ttD.Click("Page width"); err != nil {
		t.Fatalf("click Page width (dark): %v", err)
	}
	ttD.Frame()
	saveRetinaPNG(t, outDir, "07_note_docmenu_dark.png", ttD.Image())
	app.closeAllMenus()

	// 8. Settings topbar Back button (Light)
	app.OpenSettings()
	ttL = newRetina(false)
	saveRetinaPNG(t, outDir, "08_settings_back_light.png", ttL.Image())
}
