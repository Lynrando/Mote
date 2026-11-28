package shell

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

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
	if !tt.HasText("产品路线图") || !tt.HasText("0 items") {
		t.Fatalf("expected root collection '产品路线图' with '0 items' in Home List View; texts=%v", tt.Texts())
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

func TestCollectionVisualNewPropertySidePeekBlockEditorAndExpandFullPage(t *testing.T) {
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
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Click canonical "+ New" button -> creates record and opens Side-Peek drawer!
	if err := tt.Click("New record"); err != nil {
		t.Fatalf("click New record failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	cs := fx.app.colState()
	if cs.peekNoteID == "" {
		t.Fatalf("expected Side-Peek drawer opened for newly created record")
	}
	recID := cs.peekNoteID

	// Verify NO duplicate "+ New item" row exists in the table!
	if tt.HasText("+ New item") || tt.HasText("新建项目") {
		t.Fatalf("must not render duplicate bottom + New item row; texts=%v", tt.Texts())
	}

	// 2. Open Visual 2x3 New Property dialog from Side-Peek "+ Add a property".
	if err := tt.Click("Add a property"); err != nil {
		t.Fatalf("click Add a property failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Property type") || !tt.HasText("Select") || !tt.HasText("Checkbox") {
		t.Fatalf("expected visual 2x3 property type grid in New Property dialog; texts=%v", tt.Texts())
	}
	// Click "Type: Select" in the 2x3 visual type grid -> expands live Options builder!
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
		t.Fatalf("expected newly created property '渠道' visible; texts=%v", tt.Texts())
	}

	// 3. Click "Open in full page" (⤢) in Side-Peek -> expands exact same record to full-page RouteNote with live Properties header + Collection breadcrumb!
	if err := tt.Click("Open in full page"); err != nil {
		t.Fatalf("click Open in full page failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != recID {
		t.Fatalf("expected expanded full-page RouteNote(%s), got route=%v id=%q", recID, fx.app.CurrentRoute(), fx.app.CurrentTarget().ID)
	}
	if !tt.HasText("研发任务") || !tt.HasText("渠道") {
		t.Fatalf("expected Collection breadcrumb '研发任务' and record properties header '渠道' in full-page document view; texts=%v", tt.Texts())
	}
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
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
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
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete failed: %v", err)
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
