package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestCollectionDynamicViewsBoardGroupingGalleryAndFilter(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "迭代看板",
		Template: "tasks", // Has 2 Select properties: "Status" and "Priority" + "Due Date" + "Completed"
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "任务 A", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "任务 B", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	// Assign distinct Status & Priority values
	props := collectionPropsForDB(fx.st.Snapshot(), col.ID)
	var statusPropID, prioPropID string
	for _, p := range props {
		if p.Name == "Status" {
			statusPropID = p.ID
		}
		if p.Name == "Priority" {
			prioPropID = p.ID
		}
	}
	vDoing := `"opt_doing"`
	vDone := `"opt_done"`
	vHigh := `"opt_high"`
	vLow := `"opt_low"`
	_, _ = fx.ops.SetNotePropertyValue(ctx, r1.ID, statusPropID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vDoing})
	_, _ = fx.ops.SetNotePropertyValue(ctx, r2.ID, statusPropID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vDone})
	_, _ = fx.ops.SetNotePropertyValue(ctx, r1.ID, prioPropID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vHigh})
	_, _ = fx.ops.SetNotePropertyValue(ctx, r2.ID, prioPropID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vLow})
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Starts with exactly 1 default Table view.
	if views := collectionViewsForDB(fx.st.Snapshot(), col.ID); len(views) != 1 || views[0].ViewType != "table" {
		t.Fatalf("expected 1 initial table view, got %+v", views)
	}

	// 2. Click "+" ("Add view") -> add a Board view ("Board view")!
	if err := tt.Click("Add view"); err != nil {
		t.Fatalf("click Add view failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Board view"); err != nil {
		t.Fatalf("click Board view failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	// Board defaults to grouping by first Select property ("Status"), and offers Group by switcher since there are 2 Select props!
	if !tt.HasText("Group by: Status") || !tt.HasText("In Progress") || !tt.HasText("Done") {
		t.Fatalf("expected Board grouped by Status with switcher; texts=%v", tt.Texts())
	}

	// 3. Switch Board groupBy from "Status" -> "Priority"!
	if err := tt.Click("Group by"); err != nil {
		t.Fatalf("click Group by failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Group by: Priority"); err != nil {
		t.Fatalf("click Group by: Priority failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Group by: Priority") || !tt.HasText("High") || !tt.HasText("Low") {
		t.Fatalf("expected Board dynamically regrouped by Priority; texts=%v", tt.Texts())
	}

	// 4. Add a Gallery view ("Gallery view") and verify cards render cleanly!
	if err := tt.Click("Add view"); err != nil {
		t.Fatalf("click Add view for gallery failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Gallery view"); err != nil {
		t.Fatalf("click Gallery view failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("任务 A") || !tt.HasText("任务 B") {
		t.Fatalf("expected Gallery cards for 任务 A & 任务 B; texts=%v", tt.Texts())
	}

	// 5. Per-view multi-property Filter persists on Gallery view (without leaking to Table view) & clears cleanly!
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("click Filter failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter by: Status"); err != nil {
		t.Fatalf("click Filter by: Status failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Filter option: In Progress"); err != nil {
		t.Fatalf("click Filter option: In Progress failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	if !tt.HasText("Filter (1)") || !tt.HasText("Status: In Progress") || !tt.HasText("任务 A") || tt.HasText("任务 B") {
		t.Fatalf("expected active filter chip 'Status: In Progress' showing only 任务 A; texts=%v", tt.Texts())
	}
	if err := tt.Click("Clear filter"); err != nil {
		t.Fatalf("click Clear filter failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("任务 B") {
		t.Fatalf("expected 任务 B visible after clearing filter")
	}

	// 6. Clicking active "Gallery" view tab opens View Options popover -> Delete view removes Gallery while keeping remaining views!
	if _, hasInlineClose := tt.Find("Remove view: Gallery"); hasInlineClose {
		t.Fatalf("must NOT render cluttered inline × button inside view tabs")
	}
	if err := tt.Click("Gallery"); err != nil {
		t.Fatalf("click active Gallery view tab failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Delete view"); err != nil {
		t.Fatalf("click Delete view in View Options popover failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if views := collectionViewsForDB(fx.st.Snapshot(), col.ID); len(views) != 2 {
		t.Fatalf("expected 2 views left after deleting Gallery, got %d", len(views))
	}
}

func TestCollectionPerViewPropertyColumnTogglesPersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Roadmap Views",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	_, err = fx.ops.CreateView(ctx, noteops.CreateViewInput{
		DatabaseID: &dbID,
		Name:       "All Fields",
		ViewType:   "table",
	})
	if err != nil {
		t.Fatalf("CreateView failed: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Default first Table view shows all custom properties + "Last edited", and hides "Created".
	if !tt.HasText("Due Date") || !tt.HasText("Last edited") || tt.HasText("Created") {
		t.Fatalf("expected default Table view to show 'Due Date' and 'Last edited' and hide 'Created'; texts=%v", tt.Texts())
	}

	// Open "Properties" ("Shown in view") popover and toggle "Due Date" OFF, "Last edited" OFF, and "Created" ON!
	if err := tt.Click("Properties"); err != nil {
		t.Fatalf("click Properties failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Shown in view") {
		t.Fatalf("expected 'Shown in view' popover; texts=%v", tt.Texts())
	}
	if err := tt.Click("Toggle in view: Due Date"); err != nil {
		t.Fatalf("toggle Due Date failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Toggle in view: Last edited"); err != nil {
		t.Fatalf("toggle Last edited failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Toggle in view: Created"); err != nil {
		t.Fatalf("toggle Created failed: %v", err)
	}
	tt.Frame()

	// Close the Properties popover so only the table headers are in tt.Texts().
	fx.app.colState().propsMenuOpen = false
	tt.Frame()

	if tt.HasText("Due Date") || tt.HasText("Last edited") || !tt.HasText("Created") {
		t.Fatalf("expected first Table view to hide 'Due Date' & 'Last edited' and show 'Created'; texts=%v", tt.Texts())
	}

	// Switch to second view ("All Fields") -> independent VisiblePropsJSON keeps "Due Date" & "Last edited" visible and "Created" hidden!
	if err := tt.Click("All Fields"); err != nil {
		t.Fatalf("click 'All Fields' view tab failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Due Date") || !tt.HasText("Last edited") || tt.HasText("Created") {
		t.Fatalf("expected 'All Fields' view to preserve its own independent column visibility; texts=%v", tt.Texts())
	}

	// Reload from database & switch back to first "Table" view -> persisted VisiblePropsJSON restores exact visibility!
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	views := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if !strings.Contains(views[0].VisiblePropsJSON, "__edited__") || !strings.Contains(views[0].VisiblePropsJSON, "__created__") {
		t.Fatalf("expected persisted VisiblePropsJSON on first view, got %q", views[0].VisiblePropsJSON)
	}
	if err := tt.Click("Table"); err != nil {
		t.Fatalf("click 'Table' view tab failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("Due Date") || tt.HasText("Last edited") || !tt.HasText("Created") {
		t.Fatalf("expected persisted visibility restored on 'Table' view after reload; texts=%v", tt.Texts())
	}
}

func TestCollectionBoardZeroSelectGuidanceAndDocumentEmbeddedCollection(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	// Blank Collection has 0 Select properties -> Board renders "No status" + "Add group" with zero warning card!
	blankCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "空白台账",
		Template: "blank",
	})
	if err != nil {
		t.Fatal(err)
	}
	bID := blankCol.ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "条目 1", DatabaseID: &bID})
	boardV, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &bID, Name: "Board", ViewType: "board"})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(blankCol.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if err := tt.Click("Board"); err != nil {
		t.Fatalf("click Board tab failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("Board view requires a Select property to group records") {
		t.Fatalf("Board must NOT render legacy warning box; texts=%v", tt.Texts())
	}
	if !tt.HasText("No status") || !tt.HasText("Add group") || !tt.HasText("条目 1") {
		t.Fatalf("expected zero-Select Board to render 'No status', 'Add group', and '条目 1'; texts=%v", tt.Texts())
	}
	_ = boardV

	// Embed the Collection inside a standalone Document (moteCollection block) -> renders live view + ↗ jump to full Collection!
	embedDoc := &editor.DocumentAST{
		Blocks: []*editor.BlockNode{
			editor.NewParagraphBlock("项目总览正文"),
			editor.NewCollectionBlock(blankCol.ID, blankCol.Name),
		},
	}
	rawJSON := editor.EncodeDocument(embedDoc)
	docNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "季度总结文档",
		ContentJSON: rawJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenNote(docNote.ID)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("空白台账") || !tt.HasText("条目 1") {
		t.Fatalf("expected embedded Collection block '空白台账' and live record '条目 1' inside Document; texts=%v", tt.Texts())
	}

	// Click ↗ ("Open collection") -> navigates straight to RouteCollection!
	if err := tt.Click("Open collection"); err != nil {
		t.Fatalf("click Open collection failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteCollection || fx.app.CurrentTarget().ID != blankCol.ID {
		t.Fatalf("expected jump to full RouteCollection(%s), got route=%v id=%q", blankCol.ID, fx.app.CurrentRoute(), fx.app.CurrentTarget().ID)
	}
}

func TestCollectionCustomViewRenameLayoutSwitchListDuplicateReorderAndDelete(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Engineering Tracker",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID

	// Verify newly created Collection always starts with English "Table" view (never leftover Chinese "表格").
	initViews := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	initViews = collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(initViews) != 1 || initViews[0].Name != "Table" || initViews[0].ViewType != "table" {
		t.Fatalf("expected default view named 'Table', got %+v", initViews)
	}

	// Simulate an existing/imported view named "表格" so we verify renaming "表格" -> "Sprint Backlog" via UI!
	legacyName := "表格"
	if _, err := fx.ops.UpdateView(ctx, initViews[0].ID, noteops.UpdateViewInput{Name: &legacyName}); err != nil {
		t.Fatalf("UpdateView legacy name: %v", err)
	}
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Implement List View", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Polish Popover", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Click already-active "表格" tab -> opens View Options Popover; rename to "Sprint Backlog" and press Enter!
	if err := tt.Click("表格"); err != nil {
		t.Fatalf("click active view tab '表格' failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Layout") || !tt.HasText("Duplicate view") || !tt.HasText("Delete view") {
		t.Fatalf("expected View Options popover opened on active tab click; texts=%v", tt.Texts())
	}
	fx.app.colState().viewMenuName = "Sprint Backlog"
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	viewsAfterRename := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(viewsAfterRename) != 1 || viewsAfterRename[0].Name != "Sprint Backlog" {
		t.Fatalf("expected view renamed to 'Sprint Backlog', got %+v", viewsAfterRename)
	}
	if tt.HasText("表格") || !tt.HasText("Sprint Backlog") {
		t.Fatalf("expected tab updated from '表格' to 'Sprint Backlog'; texts=%v", tt.Texts())
	}

	// 2. Right-click "Sprint Backlog" tab -> opens View Options Popover -> switch layout to "List"!
	if err := tt.RightClick("Sprint Backlog"); err != nil {
		t.Fatalf("RightClick 'Sprint Backlog' tab failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Layout: List"); err != nil {
		t.Fatalf("click Layout: List failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	viewsAfterList := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if viewsAfterList[0].ViewType != "list" {
		t.Fatalf("expected ViewType switched to 'list', got %q", viewsAfterList[0].ViewType)
	}
	// Verify List view row opens Side-Peek when clicked!
	if err := tt.Click("List item: Implement List View"); err != nil {
		t.Fatalf("click List view item failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if fx.app.colState().peekNoteID != r1.ID {
		t.Fatalf("expected clicking List item to open Side-Peek for %s, got %q", r1.ID, fx.app.colState().peekNoteID)
	}
	fx.app.colState().peekNoteID = ""
	fx.app.colState().peekLoadedID = ""
	tt.Frame()

	// 3. Switch "Sprint Backlog" layout in place to "Board" and change Group by inside View Options Popover!
	if err := tt.Click("Sprint Backlog"); err != nil {
		t.Fatalf("click 'Sprint Backlog' tab failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Layout: Board"); err != nil {
		t.Fatalf("click Layout: Board failed: %v", err)
	}
	tt.Frame()
	if views := collectionViewsForDB(fx.st.Snapshot(), col.ID); views[0].ViewType != "board" {
		t.Fatalf("expected ViewType switched to 'board', got %+v", views)
	}

	// Set a filter on Sprint Backlog BEFORE duplicating so we verify Duplicate copies ViewType + FilterJSON + SortJSON!
	var prioProp model.PropertyDefinition
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), col.ID) {
		if p.Name == "Priority" {
			prioProp = p
		}
	}
	if err := tt.Click("Sprint Backlog"); err != nil {
		t.Fatalf("open View Options for Group by failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Group by: Priority"); err != nil {
		t.Fatalf("click Group by: Priority in View Options failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("click Filter failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("click Add filter failed: %v", err)
	}
	tt.Frame()
	tt.Type("List")
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	// Verify GroupBy and Rules coexist in FilterJSON without overwriting each other!
	vBeforeDup := collectionViewsForDB(fx.st.Snapshot(), col.ID)[0]
	parsedBeforeDup := parseViewFilterConfig(vBeforeDup.FilterJSON)
	if parsedBeforeDup.GroupBy != prioProp.ID || len(parsedBeforeDup.Rules) != 1 || parsedBeforeDup.Rules[0].Value != "List" {
		t.Fatalf("expected both GroupBy=%s and Filter rule preserved in FilterJSON, got %+v (raw=%s)", prioProp.ID, parsedBeforeDup, vBeforeDup.FilterJSON)
	}

	// 4. Duplicate "Sprint Backlog" -> creates and activates "Sprint Backlog copy" copying ViewType & FilterJSON!
	if err := tt.Click("Sprint Backlog"); err != nil {
		t.Fatalf("click 'Sprint Backlog' tab for duplicate failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Duplicate view"); err != nil {
		t.Fatalf("click Duplicate view failed: %v", err)
	}
	tt.Frame()

	viewsAfterDup := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(viewsAfterDup) != 2 || viewsAfterDup[1].Name != "Sprint Backlog copy" || viewsAfterDup[1].ViewType != "board" {
		t.Fatalf("expected duplicated board view 'Sprint Backlog copy' at index 1, got %+v", viewsAfterDup)
	}
	if fx.app.colState().activeViewID != viewsAfterDup[1].ID {
		t.Fatalf("expected duplicated view to become active")
	}
	if dupCfg := parseViewFilterConfig(viewsAfterDup[1].FilterJSON); dupCfg.GroupBy != prioProp.ID || len(dupCfg.Rules) != 1 {
		t.Fatalf("expected duplicated view to copy FilterJSON, got %+v", dupCfg)
	}

	// 5. Reorder views: Move "Sprint Backlog copy" left -> swaps SortOrder with "Sprint Backlog"!
	if err := tt.Click("Sprint Backlog copy"); err != nil {
		t.Fatalf("click 'Sprint Backlog copy' tab for reorder failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Move left"); err != nil {
		t.Fatalf("click Move left failed: %v", err)
	}
	tt.Frame()

	viewsAfterMove := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if viewsAfterMove[0].Name != "Sprint Backlog copy" || viewsAfterMove[1].Name != "Sprint Backlog" {
		t.Fatalf("expected 'Sprint Backlog copy' moved to index 0, got [%q, %q]", viewsAfterMove[0].Name, viewsAfterMove[1].Name)
	}

	// 6. Delete the duplicate -> removes "Sprint Backlog copy" and switches back to "Sprint Backlog"!
	if err := tt.Click("Sprint Backlog copy"); err != nil {
		t.Fatalf("click 'Sprint Backlog copy' tab for delete failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete view"); err != nil {
		t.Fatalf("click Delete view failed: %v", err)
	}
	tt.Frame()

	viewsFinal := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(viewsFinal) != 1 || viewsFinal[0].Name != "Sprint Backlog" || fx.app.colState().activeViewID != viewsFinal[0].ID {
		t.Fatalf("expected only 'Sprint Backlog' remaining & active, got %+v active=%q", viewsFinal, fx.app.colState().activeViewID)
	}

	// 7. Add a named List view via "+" ("Add view") popover with custom name input!
	if err := tt.Click("Add view"); err != nil {
		t.Fatalf("click Add view failed: %v", err)
	}
	tt.Frame()
	tt.Type("Quick Reading List")
	tt.Frame()
	if err := tt.Click("List view"); err != nil {
		t.Fatalf("click List view failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	viewsWithList := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(viewsWithList) != 2 || viewsWithList[1].Name != "Quick Reading List" || viewsWithList[1].ViewType != "list" {
		t.Fatalf("expected custom-named List view 'Quick Reading List', got %+v", viewsWithList)
	}
}

func TestCollectionUniversalZeroPropAndMultiPropertyFilterSortAndPerViewPersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()

	// Part A: Collection with ZERO custom properties -> Filter works immediately on "Name contains"!
	zeroCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Plain Notes DB",
		Template: "blank", // 0 custom properties!
	})
	if err != nil {
		t.Fatalf("CreateDatabase blank failed: %v", err)
	}
	zID := zeroCol.ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha Proposal", DatabaseID: &zID})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta Retrospective", DatabaseID: &zID})
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(zeroCol.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1440, 880, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("click Filter on 0-prop collection failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("Add a Select or Checkbox property first.") {
		t.Fatalf("must NEVER render legacy 'Add a Select or Checkbox property first.' blocker; texts=%v", tt.Texts())
	}
	if !tt.HasText("No filters applied to this view") || !tt.HasText("Name") {
		t.Fatalf("expected 0-prop Filter popover to offer built-in Name filter immediately; texts=%v", tt.Texts())
	}
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("click Add filter on 0-prop collection failed: %v", err)
	}
	tt.Frame()
	tt.Type("Alpha")
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	if !tt.HasText("Name contains Alpha") || !tt.HasText("Alpha Proposal") || tt.HasText("Beta Retrospective") {
		t.Fatalf("expected 0-prop Name contains 'Alpha' filter to keep Alpha Proposal and hide Beta Retrospective; texts=%v", tt.Texts())
	}

	// Part B: Multi-rule AND/OR filtering across Text, Number (>), Multi-select (contains), Status (is), and is empty,
	// persisted independently per view + "+ New" inheriting positive equality rules + Per-View Sort!
	richCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Release Matrix",
		Template: "blank",
	})
	if err != nil {
		t.Fatal(err)
	}
	rDB := richCol.ID
	ownerProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &rDB,
		Name:       "Owner",
		Type:       "text",
	})
	if err != nil {
		t.Fatal(err)
	}
	scoreProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &rDB,
		Name:       "Score",
		Type:       "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	tagsProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &rDB,
		Name:       "Tags",
		Type:       "multi_select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"opt_core","label":"Core","color":"blue"},{"id":"opt_ui","label":"UI","color":"purple"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	statusProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &rDB,
		Name:       "Status",
		Type:       "status",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Second view ("All Unfiltered") to verify per-view independent Filter & Sort persistence!
	allView, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{
		DatabaseID: &rDB,
		Name:       "All Items",
		ViewType:   "table",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = allView

	n1, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Charlie Engine", DatabaseID: &rDB})
	n2, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha Shell", DatabaseID: &rDB})
	n3, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Bravo Sync", DatabaseID: &rDB})

	setVal := func(noteID, propID, valType, raw string) {
		_, err := fx.ops.SetNotePropertyValue(ctx, noteID, propID, noteops.SetPropertyValueInput{
			ValueType: valType,
			ValueJSON: &raw,
		})
		if err != nil {
			t.Fatalf("SetNotePropertyValue(%s,%s): %v", noteID, propID, err)
		}
	}
	// n1: Owner="Shaw", Score=95, Tags=["opt_core","opt_ui"], Status="opt_in_progress"
	setVal(n1.ID, ownerProp.ID, "text", `"Shaw"`)
	setVal(n1.ID, scoreProp.ID, "number", `95`)
	setVal(n1.ID, tagsProp.ID, "multi_select", `["opt_core","opt_ui"]`)
	setVal(n1.ID, statusProp.ID, "status", `"opt_in_progress"`)

	// n2: Owner="Shaw", Score=40, Tags=["opt_ui"], Status="opt_in_progress"
	setVal(n2.ID, ownerProp.ID, "text", `"Shaw"`)
	setVal(n2.ID, scoreProp.ID, "number", `40`)
	setVal(n2.ID, tagsProp.ID, "multi_select", `["opt_ui"]`)
	setVal(n2.ID, statusProp.ID, "status", `"opt_in_progress"`)

	// n3: Owner="" (empty!), Score=10, Tags=["opt_core"], Status="opt_done"
	setVal(n3.ID, scoreProp.ID, "number", `10`)
	setVal(n3.ID, tagsProp.ID, "multi_select", `["opt_core"]`)
	setVal(n3.ID, statusProp.ID, "status", `"opt_done"`)
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(richCol.ID)
	tt.Frame()

	// Build 4 AND rules on "Table" view via Filter UI:
	// Rule 1: Owner contains "Shaw"
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("open Filter failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter by: Owner"); err != nil {
		t.Fatalf("click Filter by: Owner failed: %v", err)
	}
	tt.Frame()
	tt.Type("Shaw")
	tt.Frame()

	// Rule 2: Score > 50
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("add rule 2 failed: %v", err)
	}
	tt.Frame()
	// pickNextDefaultField picks Name first -> switch Rule 2 field to Score, operator to ">", value to "50"
	if err := tt.Click("Filter field: Name"); err != nil {
		t.Fatalf("click Filter field: Name failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Select filter field: Score"); err != nil {
		t.Fatalf("select Score field failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Operator for Score: ="); err != nil {
		t.Fatalf("click Score operator failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select operator: >"); err != nil {
		t.Fatalf("select '>' operator failed: %v", err)
	}
	tt.Frame()
	tt.Type("50")
	tt.Frame()

	// Rule 3: Tags contains Core
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("add rule 3 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter field: Name"); err != nil {
		t.Fatalf("click Filter field: Name for Tags failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select filter field: Tags"); err != nil {
		t.Fatalf("select Tags field failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter option: Core"); err != nil {
		t.Fatalf("pick Core option failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	// Rule 4: Status is In progress
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("add rule 4 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter field: Name"); err != nil {
		t.Fatalf("click Filter field: Name for Status failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select filter field: Status"); err != nil {
		t.Fatalf("select Status field failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter option: In progress"); err != nil {
		t.Fatalf("pick In progress option failed: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	// Under All (AND): ONLY n1 ("Charlie Engine") satisfies all 4 conditions!
	if !tt.HasText("Filter (4)") || !tt.HasText("Charlie Engine") || tt.HasText("Alpha Shell") || tt.HasText("Bravo Sync") {
		t.Fatalf("expected AND of 4 rules to match only Charlie Engine; texts=%v", tt.Texts())
	}

	// Test "+ New" inheriting positive equality rules (Status="opt_in_progress", Tags=["opt_core"])!
	if err := tt.Click("Create record"); err != nil {
		t.Fatalf("click + New (Create record) failed: %v", err)
	}
	tt.Frame()
	inheritedID := fx.app.colState().peekNoteID
	if inheritedID == "" {
		t.Fatalf("expected new record created and opened in Side-Peek")
	}
	inhVals := buildPropValueMap(fx.st.Snapshot())[inheritedID]
	if gotStatus, _ := decodeCellRawValue("status", inhVals[statusProp.ID].ValueJSON); gotStatus != "opt_in_progress" {
		t.Fatalf("expected new record to inherit Status=opt_in_progress, got %q", gotStatus)
	}
	if gotTags := decodeMultiSelectIDs(inhVals[tagsProp.ID].ValueJSON); len(gotTags) != 1 || gotTags[0] != "opt_core" {
		t.Fatalf("expected new record to inherit Tags=[opt_core], got %v", gotTags)
	}
	// Delete the test newly-created record so we continue testing exact 3 rows n1, n2, n3.
	_, _ = fx.ops.DeleteNote(ctx, inheritedID, true)
	fx.app.colState().peekNoteID = ""
	fx.app.colState().peekLoadedID = ""
	_ = fx.st.Refresh(ctx)
	tt.Frame()

	// Switch to second view "All Items" -> has 0 filters, so ALL 3 rows render!
	if err := tt.Click("All Items"); err != nil {
		t.Fatalf("switch to All Items view failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Charlie Engine") || !tt.HasText("Alpha Shell") || !tt.HasText("Bravo Sync") {
		t.Fatalf("expected All Items view to show all 3 unfiltered rows; texts=%v", tt.Texts())
	}

	// Add an "Owner is empty" filter on "All Items" view, then switch to OR with "Score > 90":
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("open Filter on All Items failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter by: Owner"); err != nil {
		t.Fatalf("click Filter by: Owner failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Operator for Owner: contains"); err != nil {
		t.Fatalf("click Operator for Owner failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select operator: is empty"); err != nil {
		t.Fatalf("select 'is empty' failed: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	// Only Bravo Sync has empty Owner!
	if !tt.HasText("Bravo Sync") || tt.HasText("Charlie Engine") || tt.HasText("Alpha Shell") {
		t.Fatalf("expected 'Owner is empty' to match only Bravo Sync; texts=%v", tt.Texts())
	}

	// Add second rule (Score > 90) and toggle Match to "Any (OR)" -> matches Bravo Sync (empty Owner) AND Charlie Engine (Score 95)!
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("re-open Filter on All Items failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add filter"); err != nil {
		t.Fatalf("click Add filter failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter field: Name"); err != nil {
		t.Fatalf("click Filter field: Name failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select filter field: Score"); err != nil {
		t.Fatalf("select Score failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Operator for Score: ="); err != nil {
		t.Fatalf("click Operator for Score failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select operator: >"); err != nil {
		t.Fatalf("select '>' failed: %v", err)
	}
	tt.Frame()
	tt.Type("90")
	tt.Frame()
	if err := tt.Click("Any (OR)"); err != nil {
		t.Fatalf("click Any (OR) failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	if !tt.HasText("Bravo Sync") || !tt.HasText("Charlie Engine") || tt.HasText("Alpha Shell") {
		t.Fatalf("expected OR filter (Owner is empty OR Score > 90) to match Bravo Sync & Charlie Engine; texts=%v", tt.Texts())
	}

	// Switch back to first "Table" view -> restores its own independent 4-rule AND filter (only Charlie Engine)!
	if err := tt.Click("Table"); err != nil {
		t.Fatalf("switch back to Table view failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Filter (4)") || !tt.HasText("Charlie Engine") || tt.HasText("Bravo Sync") {
		t.Fatalf("expected Table view to restore its persisted 4-rule filter; texts=%v", tt.Texts())
	}

	// Part C: Per-view Sort (Number ascending, Name ascending, Name descending) persisted in SortJSON!
	if err := tt.Click("All Items"); err != nil {
		t.Fatalf("switch to All Items for Sort test failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Clear filter"); err != nil {
		t.Fatalf("clear filter on All Items failed: %v", err)
	}
	tt.Frame()

	// 1. Sort by Score ascending: Bravo Sync (10) -> Alpha Shell (40) -> Charlie Engine (95)
	if err := tt.Click("Sort"); err != nil {
		t.Fatalf("click Sort failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Sort by: Score"); err != nil {
		t.Fatalf("click Sort by: Score failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	rBravo, ok1 := tt.Find("Bravo Sync")
	rAlpha, ok2 := tt.Find("Alpha Shell")
	rCharlie, ok3 := tt.Find("Charlie Engine")
	if !ok1 || !ok2 || !ok3 || !(rBravo.Y < rAlpha.Y && rAlpha.Y < rCharlie.Y) {
		t.Fatalf("expected Score ASC order Bravo(10) < Alpha(40) < Charlie(95), got Y=[%.1f, %.1f, %.1f]", rBravo.Y, rAlpha.Y, rCharlie.Y)
	}

	// 2. Switch Sort field to Name ascending: Alpha Shell -> Bravo Sync -> Charlie Engine
	if err := tt.Click("Sort"); err != nil {
		t.Fatalf("re-open Sort failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Sort field: Score"); err != nil {
		t.Fatalf("click Sort field: Score failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select sort field: Name"); err != nil {
		t.Fatalf("select Name sort field failed: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	rAlpha, _ = tt.Find("Alpha Shell")
	rBravo, _ = tt.Find("Bravo Sync")
	rCharlie, _ = tt.Find("Charlie Engine")
	if !(rAlpha.Y < rBravo.Y && rBravo.Y < rCharlie.Y) {
		t.Fatalf("expected Name ASC order Alpha < Bravo < Charlie, got Y=[%.1f, %.1f, %.1f]", rAlpha.Y, rBravo.Y, rCharlie.Y)
	}

	// 3. Toggle direction to Descending ↓: Charlie Engine -> Bravo Sync -> Alpha Shell, persisted in SortJSON!
	if err := tt.Click("Sort"); err != nil {
		t.Fatalf("open Sort for DESC toggle failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Ascending ↑"); err != nil {
		t.Fatalf("click Ascending ↑ to toggle DESC failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	rAlpha, _ = tt.Find("Alpha Shell")
	rBravo, _ = tt.Find("Bravo Sync")
	rCharlie, _ = tt.Find("Charlie Engine")
	if !(rCharlie.Y < rBravo.Y && rBravo.Y < rAlpha.Y) {
		t.Fatalf("expected Name DESC order Charlie < Bravo < Alpha, got Y=[%.1f, %.1f, %.1f]", rCharlie.Y, rBravo.Y, rAlpha.Y)
	}

	viewsAfterSort := collectionViewsForDB(fx.st.Snapshot(), richCol.ID)
	var allItemsReloaded model.View
	for _, v := range viewsAfterSort {
		if v.Name == "All Items" {
			allItemsReloaded = v
		}
	}
	persistedSorts := parseViewSortRules(allItemsReloaded.SortJSON)
	if len(persistedSorts) != 1 || persistedSorts[0].PropID != viewSysPropTitle || persistedSorts[0].Dir != "desc" {
		t.Fatalf("expected SortJSON persisted as [__title__ desc], got %+v (raw=%s)", persistedSorts, allItemsReloaded.SortJSON)
	}
}

func TestIssue36EmbeddedCollectionHorizontalScrollCleanHeaderAndNoGutterBleed(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Mote Product Roadmap",
		Template: "tasks", // Status, Priority, Due Date, Completed
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID

	// Add an "Area" select property with realistic pills ("Design", "CLI & MCP", "Desktop") and an "Owner" text property
	// so total table width exceeds the standard embedded card width and exercises horizontal scrolling.
	areaProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Area",
		Type:       "select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"opt_design","label":"Design","color":"purple"},{"id":"opt_cli","label":"CLI & MCP","color":"blue"},{"id":"opt_desktop","label":"Desktop","color":"green"}]}`),
	})
	if err != nil {
		t.Fatalf("CreateProperty Area failed: %v", err)
	}
	if _, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Owner",
		Type:       "text",
	}); err != nil {
		t.Fatalf("CreateProperty Owner failed: %v", err)
	}

	// Add Board, Gallery, and List views so the embedded header renders 4 view tabs cleanly without overlap.
	for _, vt := range []struct{ name, typ string }{
		{"Board", "board"},
		{"Gallery", "gallery"},
		{"List", "list"},
	} {
		if _, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{
			DatabaseID: &dbID,
			Name:       vt.name,
			ViewType:   vt.typ,
		}); err != nil {
			t.Fatalf("CreateView %s failed: %v", vt.name, err)
		}
	}

	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Design Tokens Overhaul", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "MCP Tooling Bridge", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	vDesign := `"opt_design"`
	vCLI := `"opt_cli"`
	_, _ = fx.ops.SetNotePropertyValue(ctx, r1.ID, areaProp.ID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vDesign})
	_, _ = fx.ops.SetNotePropertyValue(ctx, r2.ID, areaProp.ID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vCLI})

	colBlk := editor.NewCollectionBlock(col.ID, col.Name)
	embedDoc := &editor.DocumentAST{
		Blocks: []*editor.BlockNode{
			editor.NewParagraphBlock("Roadmap overview inside note."),
			colBlk,
		},
	}
	docNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Product Strategy",
		ContentJSON: editor.EncodeDocument(embedDoc),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenNote(docNote.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	// 1. Clean embedded header bar: title, action buttons, and view tabs are all present and non-overlapping.
	openAcc, okOpen := tt.Access("Open collection")
	tableAcc, okTabTable := tt.Access("Embedded view: Table")
	boardAcc, okTabBoard := tt.Access("Embedded view: Board")
	galleryAcc, okTabGallery := tt.Access("Embedded view: Gallery")
	listAcc, okTabList := tt.Access("Embedded view: List")
	var titleRect ui.Rect
	okTitle := false
	for _, acc := range tt.AccessAll() {
		if acc.Name == "Mote Product Roadmap" && acc.Bounds.X >= tableAcc.Bounds.X-20 {
			titleRect = acc.Bounds
			okTitle = true
			break
		}
	}
	if !okTitle || !okOpen || !okTabTable || !okTabBoard || !okTabGallery || !okTabList {
		t.Fatalf("missing embedded header controls: title=%v open=%v tabs=[%v,%v,%v,%v] texts=%v",
			okTitle, okOpen, okTabTable, okTabBoard, okTabGallery, okTabList, tt.Texts())
	}
	// Title row sits strictly above the view tabs row with zero overlap.
	if titleRect.Y+titleRect.H > tableAcc.Bounds.Y+1 {
		t.Fatalf("embedded title (%.1f..%.1f) overlaps view tabs row (y=%.1f)",
			titleRect.Y, titleRect.Y+titleRect.H, tableAcc.Bounds.Y)
	}
	// View tabs sit strictly left-to-right without cramping/overlapping each other.
	if tableAcc.Bounds.X+tableAcc.Bounds.W > boardAcc.Bounds.X+0.5 ||
		boardAcc.Bounds.X+boardAcc.Bounds.W > galleryAcc.Bounds.X+0.5 ||
		galleryAcc.Bounds.X+galleryAcc.Bounds.W > listAcc.Bounds.X+0.5 {
		t.Fatalf("embedded view tabs overlap horizontally: table=%+v board=%+v gallery=%+v list=%+v",
			tableAcc.Bounds, boardAcc.Bounds, galleryAcc.Bounds, listAcc.Bounds)
	}
	// Title does not collide with the right-hand "Open collection" button.
	if titleRect.X+titleRect.W > openAcc.Bounds.X {
		t.Fatalf("embedded title (right=%.1f) collides with Open collection button (x=%.1f)",
			titleRect.X+titleRect.W, openAcc.Bounds.X)
	}

	// 2. Embedded table preserves readable column widths inside embed-col-hscroll-<blockID> and scrolls horizontally!
	tblRect := fx.app.colState().lastTableRect[col.ID]
	cardRight := openAcc.Bounds.X + openAcc.Bounds.W + 12
	if tblRect.W <= cardRight-tableAcc.Bounds.X {
		t.Fatalf("expected wide embedded table (%.1f) to exceed card viewport width (%.1f) so trailing columns keep readable widths and scroll horizontally",
			tblRect.W, cardRight-tableAcc.Bounds.X)
	}
	// Verify horizontal scroll over the embedded table actually scrolls trailing columns into view.
	nameHdrBefore, okName := tt.Find("Name")
	if !okName {
		t.Fatalf("expected embedded table Name header")
	}
	scrollX := tableAcc.Bounds.X + 80
	scrollY := nameHdrBefore.Y + 40
	tt.Scroll(scrollX, scrollY, 160, 0)
	tt.Frame()
	tt.Frame()
	nameHdrAfter, okNameAfter := tt.Find("Name")
	if okNameAfter && nameHdrAfter.X >= nameHdrBefore.X-10 {
		t.Fatalf("expected horizontal scroll inside embed-col-hscroll-%s to shift table left: beforeX=%.1f afterX=%.1f",
			colBlk.ID, nameHdrBefore.X, nameHdrAfter.X)
	}
	// Scroll back to 0 for clean visual check.
	tt.Scroll(scrollX, scrollY, -200, 0)
	tt.Frame()

	// 3. Opening the ⋮⋮ block menu on the embedded Collection block must NOT bleed BlockHover() tint into the left gutter!
	// Hover the embedded collection card so its ⋮⋮ handle ("Drag or click for options") appears, then click it.
	tt.Move(titleRect.X+20, titleRect.Y+4)
	tt.Frame()
	tt.Frame()
	var colHandle ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Name == "Drag or click for options" && acc.Bounds.Y >= titleRect.Y-30 && acc.Bounds.Y <= titleRect.Y+40 {
			colHandle = acc.Bounds
			break
		}
	}
	if colHandle.W <= 0 {
		t.Fatalf("expected ⋮⋮ handle next to embedded collection card (titleY=%.1f)", titleRect.Y)
	}
	// Sample inside the 48pt left gutter (to the left of the ⋮⋮ handle/popover and below the '+' handle).
	gutterX := int(colHandle.X - 18)
	gutterY := int(nameHdrBefore.Y + 48)
	paperPx := tt.Image().RGBAAt(gutterX, gutterY)

	tt.ClickAt(colHandle.X+colHandle.W/2, colHandle.Y+colHandle.H/2)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Duplicate") || !tt.HasText("Delete") {
		t.Fatalf("expected block action menu opened for embedded Collection block, texts=%v", tt.Texts())
	}
	menuGutterPx := tt.Image().RGBAAt(gutterX, gutterY)
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	// Allow <=2 LSB ambient drop-shadow feather from the adjacent floating block menu popover;
	// a left-gutter BlockHover() blue tint bleed shifts R by ~15 and B-R by ~15.
	if diff(menuGutterPx.R, paperPx.R) > 2 || diff(menuGutterPx.G, paperPx.G) > 2 || diff(menuGutterPx.B, paperPx.B) > 2 {
		t.Fatalf("opening ⋮⋮ block menu on embedded Collection bled tint into left gutter at (%d,%d): rest=%+v menu=%+v",
			gutterX, gutterY, paperPx, menuGutterPx)
	}
}

func TestIssue36CommentsDrawerAndCollectionViewTabMatchedPillVisibility(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Visibility Check",
		Template: "tasks",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbID := col.ID
	_, err = fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &dbID, Name: "Board", ViewType: "board"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Commented Note"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Body:   "Check matched pill text layering",
		Scope:  model.CommentScopePage,
	})
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Collection active view tab matched pill ("Table") renders dark ink label ABOVE col-vtab-pill in Light mode.
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	tt.Frame()

	tabAcc, ok := tt.Access("Table")
	if !ok {
		t.Fatalf("expected active Collection Table view tab")
	}
	imgCol := tt.Image()
	darkInk := 0
	for y := int(tabAcc.Bounds.Y + 4); y < int(tabAcc.Bounds.Y+tabAcc.Bounds.H-4); y++ {
		for x := int(tabAcc.Bounds.X + 4); x < int(tabAcc.Bounds.X+tabAcc.Bounds.W-4); x++ {
			px := imgCol.RGBAAt(x, y)
			if px.R < 140 && px.G < 140 && px.B < 140 {
				darkInk++
			}
		}
	}
	if darkInk < 15 {
		t.Fatalf("Collection active view tab 'Table' (%+v) has only %d dark ink pixels — col-vtab-pill is covering label!", tabAcc.Bounds, darkInk)
	}

	// 2. Comments Drawer active segmented tab ("Open (1)") renders dark ink label ABOVE comments-drawer-tab-pill in Light mode.
	fx.app.OpenNote(note.ID)
	fx.app.OpenCommentsDrawer()
	tt.Frame()
	tt.Frame()

	openTabAcc, ok := tt.Access("Open (1)")
	if !ok {
		t.Fatalf("expected Comments Drawer 'Open (1)' tab, texts=%v", tt.Texts())
	}
	imgDrawer := tt.Image()
	drawerInk := 0
	for y := int(openTabAcc.Bounds.Y + 4); y < int(openTabAcc.Bounds.Y+openTabAcc.Bounds.H-4); y++ {
		for x := int(openTabAcc.Bounds.X + 4); x < int(openTabAcc.Bounds.X+openTabAcc.Bounds.W-4); x++ {
			px := imgDrawer.RGBAAt(x, y)
			if px.R < 140 && px.G < 140 && px.B < 140 {
				drawerInk++
			}
		}
	}
	if drawerInk < 15 {
		t.Fatalf("Comments drawer active tab 'Open (1)' (%+v) has only %d dark ink pixels — comments-drawer-tab-pill is covering label!", openTabAcc.Bounds, drawerInk)
	}
}
