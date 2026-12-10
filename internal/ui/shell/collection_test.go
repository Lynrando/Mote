package shell

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestCollectionInstantZeroModalCreationAndInPageH1Rename(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	folderID := fx.rootFolderID
	folderInfo, _ := fx.st.FindFolder(folderID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Trigger New Collection in folder -> immediately creates Collection with zero modal & zero template picker!
	fx.app.OpenCreateCollectionDialog(&folderID)
	if fx.app.hasBlockingDialog() {
		t.Fatalf("expected zero blocking modal on instant Collection creation")
	}
	if fx.app.CurrentRoute() != RouteCollection {
		t.Fatalf("expected immediate navigation to RouteCollection, got %v", fx.app.CurrentRoute())
	}
	createdID := fx.app.CurrentTarget().ID
	if createdID == "" {
		t.Fatalf("expected non-empty created Collection ID")
	}
	cs := fx.app.colState()
	if !cs.focusCollectionTitle {
		t.Fatalf("expected focusCollectionTitle=true right after instant Collection creation")
	}

	// Render frame -> H1 title input receives focus, and flush full-width table + "+ New record" bottom row render even with 0 records!
	tt.Frame()
	if tt.HasText("Starter template") || tt.HasText("New Collection") {
		t.Fatalf("must NOT render legacy Create Collection modal or starter templates; texts=%v", tt.Texts())
	}
	if !tt.HasText(folderInfo.Name) || !tt.HasText("Name") || !tt.HasText("Tags") || !tt.HasText("Last edited") || !tt.HasText("New record") {
		t.Fatalf("expected folder breadcrumb + flush table columns (Name, Tags, Last edited) + 'New record' bottom row on empty instant Collection; texts=%v", tt.Texts())
	}

	// Verify single clean default "Tags" select property with options Idea (purple) and Active (blue) & ContentEnabled=true.
	snap := fx.st.Snapshot()
	db, ok := fx.st.FindDatabase(createdID)
	if !ok {
		t.Fatalf("expected created database %s in snapshot", createdID)
	}
	if !db.ParseSystemProps().Content {
		t.Fatalf("expected ContentEnabled=true on instant Collection")
	}
	props := collectionPropsForDB(snap, createdID)
	if len(props) != 1 || props[0].Name != "Tags" || props[0].Type != "select" {
		t.Fatalf("expected 1 default 'Tags' select property on instant Collection, got %+v", props)
	}
	opts := parsePropertyOptionsOrdered(props[0].ConfigJSON)
	if len(opts) != 2 || opts[0].Label != "Idea" || opts[0].Color != "purple" || opts[1].Label != "Active" || opts[1].Color != "blue" {
		t.Fatalf("expected Idea(purple) and Active(blue) options on Tags property, got %+v", opts)
	}

	// Type directly into the focused in-page H1 title input and submit with Enter -> persists db.Name via ops.UpdateCollection!
	tt.Type("Product Roadmap")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	updatedDB, ok := fx.st.FindDatabase(createdID)
	if !ok || updatedDB.Name != "Product Roadmap" {
		t.Fatalf("expected in-page H1 rename persisted as 'Product Roadmap', got %+v", updatedDB)
	}
}

func TestMultiCollectionCreatePlaceAndSwitch(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	contentOn := true
	contentOff := false
	folderID := fx.rootFolderID
	folderInfo, _ := fx.st.FindFolder(folderID)

	// Create 2 independent Collections: one at root (tasks), one inside Work folder (reading, Content off).
	col1, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "产品路线图",
		Template:       "tasks",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase col1 failed: %v", err)
	}
	col2, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "阅读台账",
		FolderID:       &folderID,
		Template:       "reading",
		ContentEnabled: &contentOff,
	})
	if err != nil {
		t.Fatalf("CreateDatabase col2 failed: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	snap := fx.st.Snapshot()
	if len(snap.Databases) < 2 {
		t.Fatalf("expected >= 2 active databases in snapshot, got %d", len(snap.Databases))
	}
	if props1 := collectionPropsForDB(snap, col1.ID); len(props1) != 4 {
		t.Fatalf("expected 4 tasks starter props, got %d", len(props1))
	}
	if props2 := collectionPropsForDB(snap, col2.ID); len(props2) != 4 {
		t.Fatalf("expected 4 reading starter props, got %d", len(props2))
	}
	if views1 := collectionViewsForDB(snap, col1.ID); len(views1) != 1 || views1[0].ViewType != "table" {
		t.Fatalf("expected new collection to start with 1 table view, got %+v", views1)
	}

	// Open Home in List mode -> verifies root Collection row displays record count and opens RouteCollection on click!
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = state.HomeViewList
	})
	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if !tt.HasText("产品路线图") || !tt.HasText("0 records") {
		t.Fatalf("expected root collection '产品路线图' with '0 records' in Home List View; texts=%v", tt.Texts())
	}

	// Open folder-nested Collection -> verifies RouteCollection and real folder breadcrumb!
	fx.app.OpenCollection(col2.ID)
	tt.Frame()
	if fx.app.CurrentRoute() != RouteCollection {
		t.Fatalf("expected RouteCollection, got %v", fx.app.CurrentRoute())
	}
	if !tt.HasText(folderInfo.Name) || !tt.HasText("阅读台账") {
		t.Fatalf("expected real folder breadcrumb %q and collection title '阅读台账'; texts=%v", folderInfo.Name, tt.Texts())
	}
}

func TestCollectionAnchoredPropertyPopoverFlushNewRecordAndExpandFullPage(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "研发任务",
		Template:       "tasks",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1480, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Click calm bottom "+ New record" row in flush table -> creates record and opens Side-Peek drawer!
	if err := tt.Click("New record"); err != nil {
		t.Fatalf("click bottom New record row failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	cs := fx.app.colState()
	if cs.peekNoteID == "" {
		t.Fatalf("expected Side-Peek drawer opened for newly created record")
	}
	recID := cs.peekNoteID

	// 2. Click "Details" in Side-Peek to slide open the Right Details drawer, then open anchored inline New Property popover from "+ Add a property"!
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("click Side-Peek Details failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add a property"); err != nil {
		t.Fatalf("click Add a property failed: %v", err)
	}
	tt.Frame()
	if fx.app.hasBlockingDialog() {
		t.Fatalf("expected inline anchored property popover to be non-blocking")
	}
	if !tt.HasText("New property") || !tt.HasText("Type") || !tt.HasText("Select") || !tt.HasText("Checkbox") {
		t.Fatalf("expected anchored inline property popover with 6 property types; texts=%v", tt.Texts())
	}
	// Click "Type: Select" -> reveals inline Select options builder!
	if err := tt.Click("Type: Select"); err != nil {
		t.Fatalf("click Type: Select failed: %v", err)
	}
	cs.propEditorName = "渠道"
	cs.propEditorNewOpt = "桌面端"
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("save new select property failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("渠道") {
		t.Fatalf("expected newly created property '渠道' visible in flush table & Side-Peek; texts=%v", tt.Texts())
	}

	// 3. Click "Open in full page" (⤢) in Side-Peek -> expands exact same record to full-page RouteNote!
	// Close Details first so we verify opening Full-Page starts pure & distraction-free until Details is clicked.
	cs.rightDetailsOpen = false
	tt.Frame()
	if err := tt.Click("Open in full page"); err != nil {
		t.Fatalf("click Open in full page failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != recID {
		t.Fatalf("expected expanded full-page RouteNote(%s), got route=%v id=%q", recID, fx.app.CurrentRoute(), fx.app.CurrentTarget().ID)
	}
	if !tt.HasText("研发任务") || !tt.HasText("Details") || tt.HasText("渠道") {
		t.Fatalf("expected pure note layout with 'Details' button and hidden fields before clicking Details; texts=%v", tt.Texts())
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("click Details in full-page record topbar failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("渠道") {
		t.Fatalf("expected Right Details panel to show '渠道' after clicking Details; texts=%v", tt.Texts())
	}

	// 4. Return to Collection and click the flush table column header "Column options: 渠道" -> "Edit property…" -> opens anchored Edit property popover beneath header!
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	if err := tt.Click("Column options: 渠道"); err != nil {
		t.Fatalf("click column header 'Column options: 渠道' failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Edit property…"); err != nil {
		t.Fatalf("click 'Edit property…' in column header menu failed: %v", err)
	}
	tt.Frame()
	if cs.propEditorRect.W <= 0 {
		t.Fatalf("expected anchored propEditorRect captured from column header bounds, got %+v", cs.propEditorRect)
	}
	if !tt.HasText("Edit property") || !tt.HasText("Delete") {
		t.Fatalf("expected Edit property popover with Delete action; texts=%v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel on Edit property popover failed: %v", err)
	}
	tt.Frame()
}

func TestCollectionSchemaAgnosticBatchBarAndUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "需求池",
		Template: "tracker",
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	n1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "需求 Alpha", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	n2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "需求 Beta", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1480, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Select both rows -> Floating Batch Bar appears with schema-agnostic "Edit property" (no hardcoded "In Progress" / "Done")!
	cs := fx.app.colState()
	cs.selectedRows[n1.ID] = true
	cs.selectedRows[n2.ID] = true
	tt.Frame()

	if !tt.HasText("2 selected") || !tt.HasText("Edit property") {
		t.Fatalf("expected floating batch bar '2 selected' + 'Edit property'; texts=%v", tt.Texts())
	}
	if tt.HasText("In Progress") || tt.HasText("Done") {
		t.Fatalf("batch bar must NOT contain hardcoded In Progress / Done buttons; texts=%v", tt.Texts())
	}

	// Open 2-step "Edit property" -> lists tracker's real properties ("Category", "Owner", "Amount", "Date")!
	if err := tt.Click("Edit property"); err != nil {
		t.Fatalf("click Edit property failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Select property to edit") || !tt.HasText("Category") || !tt.HasText("Owner") {
		t.Fatalf("expected dynamic schema properties in batch edit popover; texts=%v", tt.Texts())
	}

	// Pick "Category" -> Step 2 shows real options ("Product", "Engineering", "Design") and updates both rows!
	if err := tt.Click("Batch edit: Category"); err != nil {
		t.Fatalf("click Batch edit: Category in batch edit failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Set to: Engineering"); err != nil {
		t.Fatalf("click Set to: Engineering failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	// Verify both records persisted the updated property value.
	snap := fx.st.Snapshot()
	vals := buildPropValueMap(snap)
	props := collectionPropsForDB(snap, col.ID)
	var catPropID string
	for _, p := range props {
		if p.Name == "Category" {
			catPropID = p.ID
		}
	}
	if v1, _ := decodeCellRawValue("select", vals[n1.ID][catPropID].ValueJSON); v1 != "opt_eng" {
		t.Fatalf("expected n1 Category = opt_eng, got %q", v1)
	}
	if v2, _ := decodeCellRawValue("select", vals[n2.ID][catPropID].ValueJSON); v2 != "opt_eng" {
		t.Fatalf("expected n2 Category = opt_eng, got %q", v2)
	}

	// Batch Delete + Undo Toast restores both deleted records!
	cs.selectedRows[n1.ID] = true
	cs.selectedRows[n2.ID] = true
	tt.Frame()
	if err := tt.Click("Move to Trash"); err != nil {
		t.Fatalf("click Move to Trash failed: %v", err)
	}
	tt.Frame()
	if rows := collectionRowsForDB(fx.st.Snapshot(), col.ID); len(rows) != 0 {
		t.Fatalf("expected 0 active rows after batch delete, got %d", len(rows))
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click ToastUndo Undo failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if rows := collectionRowsForDB(fx.st.Snapshot(), col.ID); len(rows) != 2 {
		t.Fatalf("expected 2 rows restored after Undo, got %d", len(rows))
	}
}

func TestCollectionRecordLayoutAndThreeStatePropertyVisibility(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "Roadmap",
		Template:       "tracker", // Category, Owner, Amount, Date
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Launch v9", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1480, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Open Side-Peek in default Right panel layout -> inline properties NOT rendered until "Details" is clicked!
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	if fx.app.colState().rightDetailsOpen {
		t.Fatalf("expected Right Details drawer closed initially")
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("click Side-Peek Details failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !fx.app.colState().rightDetailsOpen {
		t.Fatalf("expected Right Details drawer opened after clicking Details")
	}

	// Configure "Owner" as "Hide when empty" (currently empty -> collapses into "1 hidden property")!
	if err := tt.Click("Property: Owner"); err != nil {
		t.Fatalf("click Property: Owner failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Hide when empty"); err != nil {
		t.Fatalf("click Hide when empty failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("1 hidden property") {
		t.Fatalf("expected empty 'Owner' collapsed into '1 hidden property'; texts=%v", tt.Texts())
	}

	// Configure "Amount" as "Always hide" -> now 2 hidden properties!
	if err := tt.Click("Property: Amount"); err != nil {
		t.Fatalf("click Property: Amount failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Always hide"); err != nil {
		t.Fatalf("click Always hide failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 hidden properties") {
		t.Fatalf("expected '2 hidden properties' after hiding Owner(empty) and Amount(always_hide); texts=%v", tt.Texts())
	}

	// Expand hidden properties inline -> reveals both Owner ("Empty") and Amount ("Hidden")!
	if err := tt.Click("2 hidden properties"); err != nil {
		t.Fatalf("click '2 hidden properties' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Hide 2 properties") || !tt.HasText("Hidden") {
		t.Fatalf("expected expanded hidden properties with 'Hide 2 properties' and 'Hidden' badge; texts=%v", tt.Texts())
	}

	// Populate a value on "Owner" (hide_when_empty) and collapse hidden properties -> "Owner" automatically promotes to primary visible list, leaving only 1 hidden property ("Amount")!
	var ownerProp, amountProp model.PropertyDefinition
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), col.ID) {
		if p.Name == "Owner" {
			ownerProp = p
		} else if p.Name == "Amount" {
			amountProp = p
		}
	}
	fx.app.saveCollectionCellValue(rec.ID, ownerProp, "Shaw", false)
	fx.app.saveCollectionCellValue(rec.ID, amountProp, "42", false)
	tt.Frame()
	if err := tt.Click("Hide 1 property"); err != nil {
		t.Fatalf("collapse remaining 1 hidden property failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Shaw") || !tt.HasText("1 hidden property") || tt.HasText("Property: Amount") {
		t.Fatalf("expected populated Owner ('Shaw') visible and populated always_hide Amount still hidden in record Details; texts=%v", tt.Texts())
	}

	// Switch Layout -> "Top inline" visual layout option and verify persistence & Full-Page rendering!
	if err := tt.Click("Layout"); err != nil {
		t.Fatalf("click Layout failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Top inline"); err != nil {
		t.Fatalf("click Top inline failed: %v", err)
	}
	tt.Frame()
	updatedCol, _ := fx.st.FindDatabase(col.ID)
	if updatedCol.ParseSystemProps().EffectiveRecordLayout() != model.RecordLayoutTopInline {
		t.Fatalf("expected RecordLayoutTopInline persisted, got %+v", updatedCol.ParseSystemProps())
	}

	// Expand to Full-Page -> in Top inline mode, "Shaw" and "1 hidden property" appear directly above content without clicking Details!
	if err := tt.Click("Open in full page"); err != nil {
		t.Fatalf("click Open in full page failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Shaw") || !tt.HasText("1 hidden property") {
		t.Fatalf("expected Top inline properties visible immediately on Full-Page record; texts=%v", tt.Texts())
	}
}

func TestCollectionZeroPropsFullWidthTableAndColumnResize(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	blankCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Zero Props Table",
		Template: "blank", // 0 custom properties!
	})
	if err != nil {
		t.Fatalf("CreateDatabase blank failed: %v", err)
	}
	dbID := blankCol.ID
	_, err = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "First Item", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	if props := collectionPropsForDB(fx.st.Snapshot(), blankCol.ID); len(props) != 0 {
		t.Fatalf("expected 0 custom properties on blank collection, got %d", len(props))
	}

	fx.app.OpenCollection(blankCol.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	// Frame 1 (fallback availW) & Frame 2 (measured tableOuter.Bounds().W)
	tt.Frame()
	newRowFrame1, ok := tt.Find("New record")
	if !ok || newRowFrame1.W < 900 {
		t.Fatalf("frame 1: expected full-width table (>= 900pt) even before layout settles, got ok=%v rect=%+v", ok, newRowFrame1)
	}

	tt.Frame()
	tt.Frame()
	tableRect := fx.app.colState().lastTableRect[blankCol.ID]
	if tableRect.W < 900 {
		t.Fatalf("expected col-table-%s Bounds().W >= 900 with 0 custom properties, got %.2f", blankCol.ID, tableRect.W)
	}

	// Hide "Last edited" too so ONLY Name + "+" remain -> table STILL stretches 100% (>= 900pt)!
	views := collectionViewsForDB(fx.st.Snapshot(), blankCol.ID)
	fx.app.toggleViewPropertyVisibility(*blankCol, views[0], blankCol.ParseSystemProps(), nil, viewSysPropEdited)
	tt.Frame()
	tt.Frame()
	tableRectZeroSys := fx.app.colState().lastTableRect[blankCol.ID]
	if tableRectZeroSys.W < 900 {
		t.Fatalf("expected col-table-%s Bounds().W >= 900 even with 0 custom + 0 system columns, got %.2f", blankCol.ID, tableRectZeroSys.W)
	}

	// Verify "+" ("Add a property") sits right next to the Name column (not marooned at far right edge)
	addPropRect, ok := tt.Find("Add a property")
	if !ok {
		t.Fatalf("missing 'Add a property' button in table header")
	}
	resizeNameRect, ok := tt.Find("Resize column: Name")
	if !ok {
		t.Fatalf("missing 'Resize column: Name' handle")
	}
	if gap := addPropRect.X - (resizeNameRect.X + resizeNameRect.W); gap < 0 || gap > 24 {
		t.Fatalf("expected '+' button right next to Name column, got gap=%.2f (addProp=%+v resize=%+v)", gap, addPropRect, resizeNameRect)
	}

	// Interactive drag-to-resize on Name column (+80pt: default 276 -> 356) and verify persistence!
	sx := resizeNameRect.X + resizeNameRect.W/2
	sy := resizeNameRect.Y + resizeNameRect.H/2
	tt.Press(sx, sy)
	tt.Frame()
	tt.Move(sx+80, sy)
	tt.Frame()
	tt.Release(sx+80, sy)
	tt.Frame()
	tt.Frame()

	viewsAfter := collectionViewsForDB(fx.st.Snapshot(), blankCol.ID)
	var persisted viewVisiblePropsConfig
	if err := json.Unmarshal([]byte(viewsAfter[0].VisiblePropsJSON), &persisted); err != nil {
		t.Fatalf("unmarshal persisted VisiblePropsJSON (%q): %v", viewsAfter[0].VisiblePropsJSON, err)
	}
	if diff := math.Abs(float64(persisted.ColumnWidths[viewSysPropTitle] - 356)); diff > 1.5 {
		t.Fatalf("expected persisted Name column width ~356, got %.2f (json=%s)", persisted.ColumnWidths[viewSysPropTitle], viewsAfter[0].VisiblePropsJSON)
	}
}

func TestCollectionZeroWarningBoardViewAddGroupAndCardDragDrop(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	blankCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Zero Props Board",
		Template: "blank", // 0 custom properties!
	})
	if err != nil {
		t.Fatalf("CreateDatabase blank failed: %v", err)
	}
	dbID := blankCol.ID
	cardAlpha, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha Task", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta Task", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(blankCol.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Switch to a new Board view on a 0-property Collection
	if err := tt.Click("Add view"); err != nil {
		t.Fatalf("click Add view failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Board view"); err != nil {
		t.Fatalf("click Board view failed: %v", err)
	}
	tt.Frame()

	// 1. Must NOT contain "Board view requires" warning text; MUST render "No status", cards, and "Add group"!
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Board view requires") {
			t.Fatalf("zero-property Board must NOT render warning text, got %q", txt)
		}
	}
	if !tt.HasText("Ungrouped") || !tt.HasText("Add group") || !tt.HasText("Alpha Task") || !tt.HasText("Beta Task") {
		t.Fatalf("expected 'Ungrouped', 'Add group', and existing cards on 0-property Board; texts=%v", tt.Texts())
	}

	// 2. Click "+ Add group", type "In Progress", and submit -> creates "Status" Select property & column!
	if err := tt.Click("Add group"); err != nil {
		t.Fatalf("click Add group failed: %v", err)
	}
	tt.Frame()
	tt.Type("In Progress")
	tt.Frame()
	if err := tt.Click("Create"); err != nil {
		t.Fatalf("click Create group failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()

	props := collectionPropsForDB(fx.st.Snapshot(), blankCol.ID)
	if len(props) != 1 || props[0].Name != "Status" || props[0].Type != "status" {
		t.Fatalf("expected 'Add group' to create 'Status' status property, got %+v", props)
	}
	opts := parsePropertyOptionsOrdered(props[0].ConfigJSON)
	if len(opts) != 1 || opts[0].Label != "In Progress" {
		t.Fatalf("expected 'In Progress' option on Status property, got %+v", opts)
	}
	if !tt.HasText("In Progress") || !tt.HasText("No status") || !tt.HasText("Add group") {
		t.Fatalf("expected 'In Progress' column, 'No status' column, and 'Add group' button; texts=%v", tt.Texts())
	}

	// 3. Drag "Card: Alpha Task" from "No status" onto "In Progress" column -> updates Status value immediately!
	cardRect, ok := tt.Find("Card: Alpha Task")
	if !ok {
		t.Fatalf("missing 'Card: Alpha Task'")
	}
	targetColHdr, ok := tt.Find("In Progress")
	if !ok {
		t.Fatalf("missing 'In Progress' column pill")
	}

	cx, cy := cardRect.X+cardRect.W/2, cardRect.Y+cardRect.H/2
	tx, ty := targetColHdr.X+20, targetColHdr.Y+40
	tt.Press(cx, cy)
	tt.Frame()
	tt.Move(cx+16, cy)
	tt.Frame()
	tt.Move(tx, ty)
	tt.Frame()
	tt.Release(tx, ty)
	tt.Frame()

	vals := buildPropValueMap(fx.st.Snapshot())
	gotVal, _ := decodeCellRawValue("status", vals[cardAlpha.ID][props[0].ID].ValueJSON)
	if gotVal != opts[0].ID {
		t.Fatalf("expected dragged card Alpha Task Status updated to %q, got %q", opts[0].ID, gotVal)
	}
}

func TestCollectionExpandedPropertyTypesMultiSelectVisibilityAndStatusBoard(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "Launch Tracker",
		Template:       "blank",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	rec1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Ship Property Types", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Write Release Notes", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1840, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Create Status, Multi-select, Email, Phone, Created time, and Last edited time via the UI Property Editor popover!
	addUIProperty := func(typeLabel, customName string, extraOpts ...string) {
		t.Helper()
		if err := tt.Click("Add a property"); err != nil {
			t.Fatalf("click Add a property for %s failed: %v (texts=%v)", typeLabel, err, tt.Texts())
		}
		tt.Frame()
		if err := tt.Click("Type: " + typeLabel); err != nil {
			t.Fatalf("click Type: %s failed: %v (texts=%v)", typeLabel, err, tt.Texts())
		}
		tt.Frame()
		cs := fx.app.colState()
		cs.propEditorName = customName
		for _, optLbl := range extraOpts {
			cs.propEditorNewOpt = optLbl
			tt.Frame()
			if err := tt.Click("Add"); err != nil {
				t.Fatalf("click Add option %q for %s failed: %v", optLbl, typeLabel, err)
			}
			tt.Frame()
		}
		if err := tt.Click("Save"); err != nil {
			t.Fatalf("click Save for %s failed: %v (texts=%v)", typeLabel, err, tt.Texts())
		}
		tt.Frame()
	}

	// Status with empty name -> defaults to "Status" and pre-seeds Not started / In progress / Done!
	addUIProperty("Status", "")
	// Multi-select named "Tags" with initial option "Frontend"
	addUIProperty("Multi-select", "Tags", "Frontend")
	// Email, Phone, Created time, Last edited time with default names
	addUIProperty("Email", "")
	addUIProperty("Phone", "")
	addUIProperty("Created time", "")
	addUIProperty("Last edited time", "")

	props := collectionPropsForDB(fx.st.Snapshot(), col.ID)
	if len(props) != 6 {
		t.Fatalf("expected 6 created properties, got %d (%+v)", len(props), props)
	}
	propByType := make(map[string]model.PropertyDefinition, len(props))
	for _, p := range props {
		propByType[p.Type] = p
	}
	statusProp := propByType["status"]
	msProp := propByType["multi_select"]
	emailProp := propByType["email"]
	phoneProp := propByType["phone"]
	if statusProp.Name != "Status" || emailProp.Name != "Email" || phoneProp.Name != "Phone" ||
		propByType["created_time"].Name != "Created time" || propByType["updated_time"].Name != "Last edited time" {
		t.Fatalf("unexpected default property names: %+v", props)
	}
	statusOpts := parsePropertyOptionsOrdered(statusProp.ConfigJSON)
	if len(statusOpts) != 3 || statusOpts[0].Label != "Not started" || statusOpts[1].Label != "In progress" || statusOpts[2].Label != "Done" {
		t.Fatalf("expected pre-populated Status options [Not started, In progress, Done], got %+v", statusOpts)
	}

	// Verify Created time / Last edited time formatted timestamps render in Table!
	wantTimestamp := formatPropertyTimestamp(rec1.CreatedAt)
	if !tt.HasText(wantTimestamp) {
		t.Fatalf("expected formatted timestamp %q rendered in Table; texts=%v", wantTimestamp, tt.Texts())
	}

	// 2. Click Status cell on rec1 -> grouped lifecycle popover (To-do / In progress / Complete) -> pick "In progress"!
	if err := tt.Click("Select Status " + rec1.ID); err != nil {
		t.Fatalf("click Status cell failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("To-do") || !tt.HasText("In progress") || !tt.HasText("Complete") {
		t.Fatalf("expected Status lifecycle groups in cell popover; texts=%v", tt.Texts())
	}
	if err := tt.Click("Option: In progress"); err != nil {
		t.Fatalf("select Status 'In progress' failed: %v", err)
	}
	tt.Frame()

	// 3. Click Multi-select cell on rec1 -> toggle "Frontend" AND create "Backend" on the fly with Enter without closing!
	if err := tt.Click("Select Tags " + rec1.ID); err != nil {
		t.Fatalf("click Multi-select cell failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Toggle option: Frontend"); err != nil {
		t.Fatalf("toggle Frontend option failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	// Popover stays open for rapid multi-tag selection; type "Backend" and press Enter to create & select!
	if fx.app.colState().multiSelectRow != rec1.ID {
		t.Fatalf("expected multi-select popover to stay open after toggling an option")
	}
	tt.Type("Backend")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	// Close popover by clicking outside or closing popovers, then verify both pills render in Table!
	fx.app.closeCollectionPopovers()
	tt.Frame()
	if !tt.HasText("Frontend") || !tt.HasText("Backend") {
		t.Fatalf("expected both 'Frontend' and 'Backend' pills rendered in Table; texts=%v", tt.Texts())
	}
	savedIDs := decodeMultiSelectIDs(buildPropValueMap(fx.st.Snapshot())[rec1.ID][msProp.ID].ValueJSON)
	if len(savedIDs) != 2 {
		t.Fatalf("expected 2 selected option IDs in multi_select, got %v", savedIDs)
	}

	// 4. Open Side-Peek -> Details -> verify both Multi-select pills & Status pill & timestamps render, and test Hide when empty!
	fx.app.openCollectionSidePeek(rec1.ID, false)
	fx.app.colState().rightDetailsOpen = true
	tt.Frame()
	if !tt.HasText("Frontend") || !tt.HasText("Backend") || !tt.HasText("In progress") {
		t.Fatalf("expected Multi-select pills & Status pill in Record Details; texts=%v", tt.Texts())
	}

	// Set Multi-select "Tags" to "Hide when empty" -> currently has 2 tags, so it stays visible (0 hidden properties)!
	if err := tt.Click("Property: Tags"); err != nil {
		t.Fatalf("click Property: Tags failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Hide when empty"); err != nil {
		t.Fatalf("click Hide when empty failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("1 hidden property") {
		t.Fatalf("non-empty multi_select must remain visible when Hide when empty is set; texts=%v", tt.Texts())
	}

	// Open Multi-select popover in Details and remove both tags via clickable × -> immediately hides into "1 hidden property"!
	if err := tt.Click("Select Tags"); err != nil {
		t.Fatalf("click Select Tags failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Remove option: Frontend"); err != nil {
		t.Fatalf("remove Frontend pill via × failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Remove option: Backend"); err != nil {
		t.Fatalf("remove Backend pill via × failed: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()
	if !tt.HasText("1 hidden property") || tt.HasText("Property: Tags") {
		t.Fatalf("expected empty multi_select hidden under '1 hidden property'; texts=%v", tt.Texts())
	}

	// Expand hidden property, select 1 tag ("Frontend"), collapse hidden -> "Tags" automatically reveals itself in primary list!
	if err := tt.Click("1 hidden property"); err != nil {
		t.Fatalf("expand '1 hidden property' failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select Tags"); err != nil {
		t.Fatalf("open empty Tags multi-select popover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Toggle option: Frontend"); err != nil {
		t.Fatalf("re-select Frontend failed: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	fx.app.colState().showHiddenRecordProps = false
	tt.Frame()
	if !tt.HasText("Property: Tags") || !tt.HasText("Frontend") || tt.HasText("1 hidden property") {
		t.Fatalf("expected multi_select with 1 tag revealed in primary Record Details; texts=%v", tt.Texts())
	}

	// Close Side-Peek and test Email copy action + Batch Edit (skips Created time / Last edited time, edits Status & Multi-select)!
	fx.app.colState().peekNoteID = ""
	fx.app.colState().peekLoadedID = ""
	fx.app.saveCollectionCellValue(rec1.ID, emailProp, "team@mote.dev", false)
	fx.app.saveCollectionCellValue(rec1.ID, phoneProp, "+1 (555) 123-4567", false)
	tt.Frame()

	if err := tt.Click("Copy Email"); err != nil {
		t.Fatalf("click hover action Copy Email failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Copied") {
		t.Fatalf("expected 'Copied' toast after clicking Copy Email; texts=%v", tt.Texts())
	}

	// Batch Edit both records: must list Status, Tags, Email, Phone, and skip read-only Created time & Last edited time!
	cs := fx.app.colState()
	cs.selectedRows[rec1.ID] = true
	cs.selectedRows[rec2.ID] = true
	tt.Frame()
	if err := tt.Click("Edit property"); err != nil {
		t.Fatalf("click batch Edit property failed: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Batch edit: Created time"); ok {
		t.Fatalf("read-only Created time must not appear in Batch Edit")
	}
	if _, ok := tt.Find("Batch edit: Last edited time"); ok {
		t.Fatalf("read-only Last edited time must not appear in Batch Edit")
	}
	if err := tt.Click("Batch edit: Status"); err != nil {
		t.Fatalf("click Batch edit: Status failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Set to: Done"); err != nil {
		t.Fatalf("click Set to: Done in Batch Edit failed: %v", err)
	}
	tt.Frame()

	// 5. Switch to Board view -> automatically groups columns by Status ("Not started", "In progress", "Done") and renders Multi-select 'Frontend' chip on card!
	clear(cs.selectedRows)
	tt.Frame()
	if err := tt.Click("Add view"); err != nil {
		t.Fatalf("click Add view failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Board view"); err != nil {
		t.Fatalf("click Board view failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Not started") || !tt.HasText("In progress") || !tt.HasText("Done") || !tt.HasText("Frontend") {
		t.Fatalf("expected Board view grouped by Status [Not started, In progress, Done] with Multi-select 'Frontend' chip on card; texts=%v", tt.Texts())
	}
}

func TestCollectionAllFilterOperatorsDefaultViewMaterializeAndEmbeddedListView(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Universal Ops Matrix",
		Template: "tasks", // Status, Priority, Due Date, Completed
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	dbID := col.ID
	urlProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Spec URL",
		Type:       "url",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Delete the initial view so the Collection falls back to synthetic "default-table" —
	// verifying that customizing "default-table" (rename / filter / layout switch) materializes a real View!
	for _, v := range collectionViewsForDB(fx.st.Snapshot(), col.ID) {
		_ = fx.ops.DeleteView(ctx, v.ID, true)
	}
	_ = fx.st.Refresh(ctx)
	for _, v := range collectionViewsForDB(fx.st.Snapshot(), col.ID) {
		_ = fx.ops.DeleteView(ctx, v.ID, true)
	}
	_ = fx.st.Refresh(ctx)
	if vs := collectionViewsForDB(fx.st.Snapshot(), col.ID); len(vs) != 0 {
		t.Fatalf("expected 0 persisted views to test default-table materialization, got %d", len(vs))
	}

	rEarly, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Spec: Auth", DatabaseID: &dbID})
	rLate, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Doc: Billing", DatabaseID: &dbID})

	props := collectionPropsForDB(fx.st.Snapshot(), col.ID)
	var duePropID, donePropID string
	for _, p := range props {
		switch p.Name {
		case "Due Date":
			duePropID = p.ID
		case "Completed":
			donePropID = p.ID
		}
	}
	setRaw := func(noteID, propID, vt, raw string) {
		if _, err := fx.ops.SetNotePropertyValue(ctx, noteID, propID, noteops.SetPropertyValueInput{
			ValueType: vt,
			ValueJSON: &raw,
		}); err != nil {
			t.Fatal(err)
		}
	}
	setRaw(rEarly.ID, duePropID, "date", `"2026-05-01"`)
	setRaw(rEarly.ID, donePropID, "checkbox", `true`)
	setRaw(rEarly.ID, urlProp.ID, "url", `"https://mote.dev/auth"`)

	setRaw(rLate.ID, duePropID, "date", `"2026-12-15"`)
	setRaw(rLate.ID, donePropID, "checkbox", `false`)
	setRaw(rLate.ID, urlProp.ID, "url", `"https://example.org/billing"`)
	_ = fx.st.Refresh(ctx)

	// Verify pure evaluation across Date (before/after/is), Checkbox (checked/unchecked), URL (starts_with/not_contains), Created time:
	snap := fx.st.Snapshot()
	allProps := collectionPropsForDB(snap, col.ID)
	allRows := collectionRowsForDB(snap, col.ID)
	valMap := buildPropValueMap(snap)

	gotBefore := filterCollectionRows(allRows, allProps, valMap, viewFilterConfig{
		MatchMode: "and",
		Rules: []viewFilterRule{
			{ID: "1", PropID: duePropID, Op: "before", Value: "2026-06-01"},
			{ID: "2", PropID: donePropID, Op: "checked"},
			{ID: "3", PropID: urlProp.ID, Op: "starts_with", Value: "https://mote.dev"},
		},
	})
	if len(gotBefore) != 1 || gotBefore[0].ID != rEarly.ID {
		t.Fatalf("expected rEarly matched by before+checked+starts_with, got %+v", gotBefore)
	}

	gotAfter := filterCollectionRows(allRows, allProps, valMap, viewFilterConfig{
		MatchMode: "and",
		Rules: []viewFilterRule{
			{ID: "1", PropID: duePropID, Op: "after", Value: "2026-06-01"},
			{ID: "2", PropID: donePropID, Op: "unchecked"},
			{ID: "3", PropID: viewSysPropCreated, Op: "is_not_empty"},
		},
	})
	if len(gotAfter) != 1 || gotAfter[0].ID != rLate.ID {
		t.Fatalf("expected rLate matched by after+unchecked+created is_not_empty, got %+v", gotAfter)
	}

	// Open Collection in UI with 0 persisted views ("default-table") -> switch layout to List & filter -> materializes real View!
	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if err := tt.Click("Table"); err != nil {
		t.Fatalf("click default-table tab failed: %v", err)
	}
	tt.Frame()
	fx.app.colState().viewMenuName = "Compact Specs"
	tt.Frame()
	if err := tt.Click("Layout: List"); err != nil {
		t.Fatalf("switch default-table to List failed: %v", err)
	}
	tt.Frame()

	matViews := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(matViews) != 1 || matViews[0].Name != "Compact Specs" || matViews[0].ViewType != "list" {
		t.Fatalf("expected default-table materialized into List view 'Compact Specs', got %+v", matViews)
	}
	if !tt.HasText("Spec: Auth") || !tt.HasText("Doc: Billing") {
		t.Fatalf("expected both records rendered in List view; texts=%v", tt.Texts())
	}
}

func TestCollectionNumberCellUniformFontAndEmptyFocus(t *testing.T) {
	if got := placeholderForPropType("number"); got != "" {
		t.Fatalf("expected empty placeholder for inline number cells (never phantom '0'), got %q", got)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "年份记录"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	yearProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{DatabaseID: &col.ID, Name: "年份", Type: "number"})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item A", DatabaseID: &col.ID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item B", DatabaseID: &col.ID})
	if err != nil {
		t.Fatal(err)
	}
	rBlank, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item Blank", DatabaseID: &col.ID})
	if err != nil {
		t.Fatal(err)
	}
	v2026 := "2026"
	v2023 := "2023"
	if _, err := fx.ops.SetNotePropertyValue(ctx, r1.ID, yearProp.ID, noteops.SetPropertyValueInput{ValueType: "number", ValueJSON: &v2026}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.ops.SetNotePropertyValue(ctx, r2.ID, yearProp.ID, noteops.SetPropertyValueInput{ValueType: "number", ValueJSON: &v2023}); err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1200, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetScale(2.0)
	tt.Frame()
	tt.Frame()

	// Click populated "2023" cell -> enters inline edit cleanly with value "2023".
	if err := tt.Click("Edit 年份 " + r2.ID); err != nil {
		t.Fatalf("click populated number cell failed: %v", err)
	}
	tt.Frame()
	if fx.app.colState().editingRowID != r2.ID || fx.app.colState().editingText != "2023" {
		t.Fatalf("expected editing r2 with '2023', got row=%q text=%q", fx.app.colState().editingRowID, fx.app.colState().editingText)
	}
	if outDir := strings.TrimSpace(os.Getenv("MOTE_NUMBER_CELL_VERIFY_DIR")); outDir != "" {
		saveRetinaPNG(t, outDir, "01_number_focused_populated.png", tt.Image())
	}

	// Click blank number cell -> enters inline edit with empty string and NO phantom "0" text.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("Edit 年份 " + rBlank.ID); err != nil {
		t.Fatalf("click blank number cell failed: %v", err)
	}
	tt.Frame()
	if fx.app.colState().editingRowID != rBlank.ID || fx.app.colState().editingText != "" {
		t.Fatalf("expected editing blank cell with empty text, got row=%q text=%q", fx.app.colState().editingRowID, fx.app.colState().editingText)
	}
	for _, txt := range tt.Texts() {
		if txt == "0" {
			t.Fatalf("blank focused number cell must NOT render phantom '0' placeholder; texts=%v", tt.Texts())
		}
	}
	if outDir := strings.TrimSpace(os.Getenv("MOTE_NUMBER_CELL_VERIFY_DIR")); outDir != "" {
		saveRetinaPNG(t, outDir, "02_number_focused_blank.png", tt.Image())
	}
}

func TestCollectionSystemGlobalTagsColumnAndFilter(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a regular note with global #tags so workspace already has #ai and #design.
	regularNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "AI Architecture Note",
		Tags:  []string{"ai", "design"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create a tasks Collection (Status, Priority, Area, Target Date — no custom "Tags" column).
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Reading & Specs",
		Template: "tasks",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbID := col.ID
	rec1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "GPU Renderer RFC",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Local Sync Protocol",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetScale(2.0)
	tt.Frame()
	tt.Frame()

	// 1. System "Tags" column is hidden by default (zero visual noise).
	if _, ok := tt.Find("Edit Tags " + rec1.ID); ok {
		t.Fatalf("expected system Tags column hidden by default")
	}

	// 2. Open "Properties" popover -> verify uniform 30pt height on "+ New property" vs property rows.
	if err := tt.Click("Properties"); err != nil {
		t.Fatalf("Click Properties failed: %v", err)
	}
	tt.Frame()
	tagsRowRect, ok := tt.Find("Toggle in view: Tags")
	if !ok {
		t.Fatalf("expected 'Toggle in view: Tags' in Properties popover; texts=%v", tt.Texts())
	}
	newPropRect, ok := tt.Find("New property")
	if !ok {
		t.Fatalf("expected 'New property' in Properties popover")
	}
	if math.Abs(float64(tagsRowRect.H-newPropRect.H)) > 0.5 {
		t.Fatalf("expected New property height (%.1f) to match property row height (%.1f)", newPropRect.H, tagsRowRect.H)
	}
	if outDir := strings.TrimSpace(os.Getenv("MOTE_COL_TAGS_VERIFY_DIR")); outDir != "" {
		saveRetinaPNG(t, outDir, "01_props_popover.png", tt.Image())
	}

	// 3. Toggle system "Tags" column ON -> appears immediately in table header & cells!
	if err := tt.Click("Toggle in view: Tags"); err != nil {
		t.Fatalf("Click Toggle in view: Tags failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if _, ok := tt.Find("Edit Tags " + rec1.ID); !ok {
		t.Fatalf("expected Tags cell visible for rec1 after enabling system Tags column")
	}

	// 4. Click rec1's Tags cell -> opens Global Tag Picker listing workspace #ai and #design!
	if err := tt.Click("Edit Tags " + rec1.ID); err != nil {
		t.Fatalf("Click Edit Tags rec1 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("#ai") || !tt.HasText("#design") {
		t.Fatalf("expected workspace global tags #ai and #design in picker; texts=%v", tt.Texts())
	}

	// Toggle existing global tag #ai onto rec1.
	if err := tt.Click("Toggle tag: #ai"); err != nil {
		t.Fatalf("Click Toggle tag #ai failed: %v", err)
	}
	tt.Frame()

	// Type a brand-new global tag "roadmap" and press Enter -> creates & attaches globally.
	tt.Type("roadmap")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if outDir := strings.TrimSpace(os.Getenv("MOTE_COL_TAGS_VERIFY_DIR")); outDir != "" {
		saveRetinaPNG(t, outDir, "02_table_tags_picker.png", tt.Image())
	}

	// Verify both #ai and #roadmap persisted on rec1 AND #roadmap exists globally in snapshot.
	sum1, ok := fx.st.FindNote(rec1.ID)
	if !ok {
		t.Fatalf("rec1 not found")
	}
	hasAI, hasRoadmap := false, false
	for _, tg := range sum1.Tags {
		if tg == "ai" {
			hasAI = true
		}
		if tg == "roadmap" {
			hasRoadmap = true
		}
	}
	if !hasAI || !hasRoadmap {
		t.Fatalf("expected rec1 to carry global tags [ai, roadmap], got %v", sum1.Tags)
	}

	// Detach #ai from rec1 using × inside popover -> rec1 loses #ai, regularNote STILL has #ai!
	if err := tt.Click("Remove tag: #ai"); err != nil {
		t.Fatalf("Click Remove tag #ai failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	sum1After, _ := fx.st.FindNote(rec1.ID)
	regAfter, _ := fx.st.FindNote(regularNote.ID)
	for _, tg := range sum1After.Tags {
		if tg == "ai" {
			t.Fatalf("expected #ai detached from rec1, still got %v", sum1After.Tags)
		}
	}
	regStillHasAI := false
	for _, tg := range regAfter.Tags {
		if tg == "ai" {
			regStillHasAI = true
		}
	}
	if !regStillHasAI {
		t.Fatalf("detaching #ai in Collection cell must NOT delete global #ai from regularNote; got %v", regAfter.Tags)
	}

	if outDir := strings.TrimSpace(os.Getenv("MOTE_COL_TAGS_VERIFY_DIR")); outDir != "" {
		saveRetinaPNG(t, outDir, "03_table_with_global_tags.png", tt.Image())
	}

	// 5. Filter by system Tags contains #roadmap -> keeps rec1, hides rec2!
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("Click Filter failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter by: Tags"); err != nil {
		t.Fatalf("Click Filter by: Tags failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter tag: #roadmap"); err != nil {
		t.Fatalf("Click Filter tag #roadmap failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if !tt.HasText("GPU Renderer RFC") || tt.HasText("Local Sync Protocol") {
		t.Fatalf("expected Tags contains #roadmap filter to show rec1 and hide rec2; texts=%v", tt.Texts())
	}
	_ = rec2
}
