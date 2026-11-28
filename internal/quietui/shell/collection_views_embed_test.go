package shell

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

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

	// 5. Generic 2-step property filter persists across views & clears cleanly!
	cs := fx.app.colState()
	cs.filterPropID = statusPropID
	cs.filterValue = "opt_doing"
	tt.Frame()
	if !tt.HasText("Status: In Progress") || !tt.HasText("任务 A") || tt.HasText("任务 B") {
		t.Fatalf("expected active filter chip 'Status: In Progress' showing only 任务 A; texts=%v", tt.Texts())
	}
	if err := tt.Click("Clear filter"); err != nil {
		t.Fatalf("click Clear filter failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("任务 B") {
		t.Fatalf("expected 任务 B visible after clearing filter")
	}

	// 6. Remove Gallery view when > 1 views exist -> persists deletion while keeping remaining views!
	if err := tt.Click("Remove view: Gallery"); err != nil {
		t.Fatalf("click Remove view: Gallery failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if views := collectionViewsForDB(fx.st.Snapshot(), col.ID); len(views) != 2 {
		t.Fatalf("expected 2 views left after deleting Gallery, got %d", len(views))
	}
}

func TestCollectionBoardZeroSelectGuidanceAndDocumentEmbeddedCollection(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	// Blank Collection has 0 Select properties -> Board shows 1-click "Add a property" prompt!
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
	if !tt.HasText("Board view requires a Select property to group records") || !tt.HasText("Add a property") {
		t.Fatalf("expected zero-Select Board guidance with 'Add a property' button; texts=%v", tt.Texts())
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
