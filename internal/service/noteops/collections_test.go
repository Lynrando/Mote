package noteops_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func setupCollectionsOps(t *testing.T) (*noteops.Service, *events.Broker) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	broker := events.NewBroker()
	svc := noteops.NewService(store, broker)
	fixed := time.Date(2026, 5, 10, 14, 30, 0, 0, time.UTC)
	svc.SetNowFunc(func() time.Time { return fixed })
	return svc, broker
}

func TestCollectionsAll12PropertyTypesViewsFiltersSortsAndRecords(t *testing.T) {
	ctx := context.Background()
	ops, broker := setupCollectionsOps(t)
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	drainEvents := func() []model.ChangeEvent {
		var out []model.ChangeEvent
		for {
			select {
			case ev := <-sseCh:
				out = append(out, ev)
			default:
				return out
			}
		}
	}

	// 1. Create folder + blank Collection (default layout = right_details, 1 Table view, 0 starter props) + embedded Collection.
	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Product/Specs"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	_ = drainEvents()

	col, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:        "Engineering Tracker",
		Folder:      "Product/Specs",
		Icon:        "🚀",
		Description: "Q2 deliverables",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if col.RecordLayout != model.RecordLayoutRightDetails || col.IsEmbedded || col.FolderPath != "Product/Specs" {
		t.Fatalf("unexpected created collection: %+v", col)
	}
	if len(col.Properties) != 0 || len(col.Views) != 1 || col.Views[0].ViewType != "table" || col.Views[0].Name != "Table" {
		t.Fatalf("expected blank collection with 0 props and 1 Table view, got props=%d views=%+v", len(col.Properties), col.Views)
	}

	evts := drainEvents()
	var sawDBUpsert, sawViewUpsert bool
	for _, ev := range evts {
		if ev.Entity == "database" && ev.ID == col.ID && ev.Action == "upsert" {
			sawDBUpsert = true
		}
		if ev.Entity == "view" && ev.ID == col.Views[0].ID && ev.Action == "upsert" {
			sawViewUpsert = true
		}
	}
	if !sawDBUpsert || !sawViewUpsert {
		t.Fatalf("expected SSE database+view upserts on CreateCollection, got %+v", evts)
	}

	embCol, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:         "Inline Subtasks",
		IsEmbedded:   true,
		RecordLayout: model.RecordLayoutTopInline,
	})
	if err != nil {
		t.Fatalf("CreateCollection embedded: %v", err)
	}
	if !embCol.IsEmbedded || embCol.RecordLayout != model.RecordLayoutTopInline {
		t.Fatalf("expected embedded top_inline collection, got %+v", embCol)
	}

	// ListCollections excludes embedded by default and includes when includeEmbedded=true.
	standaloneList, err := ops.ListCollections(ctx, false, false)
	if err != nil || len(standaloneList) != 1 || standaloneList[0].ID != col.ID {
		t.Fatalf("expected 1 standalone collection, got %+v err=%v", standaloneList, err)
	}
	allList, err := ops.ListCollections(ctx, false, true)
	if err != nil || len(allList) != 2 {
		t.Fatalf("expected 2 collections with includeEmbedded=true, got %d err=%v", len(allList), err)
	}

	// Resolve Collection by case-insensitive name and by short UUID prefix.
	byName, err := ops.GetCollection(ctx, "engineering tracker")
	if err != nil || byName.ID != col.ID {
		t.Fatalf("GetCollection by case-insensitive name failed: %v %+v", err, byName)
	}
	byPrefix, err := ops.GetCollection(ctx, col.ShortID)
	if err != nil || byPrefix.ID != col.ID {
		t.Fatalf("GetCollection by ShortID failed: %v %+v", err, byPrefix)
	}

	// UpdateCollection: switch record_layout to top_inline, verify desktop system_props_json compatibility, then move to root.
	topLayout := model.RecordLayoutTopInline
	updatedCol, err := ops.UpdateCollection(ctx, "Engineering Tracker", noteops.UpdateDatabaseInput{
		RecordLayout: &topLayout,
		MoveToRoot:   true,
	})
	if err != nil {
		t.Fatalf("UpdateCollection: %v", err)
	}
	if updatedCol.RecordLayout != model.RecordLayoutTopInline || updatedCol.FolderID != nil {
		t.Fatalf("expected top_inline at root, got %+v", updatedCol)
	}
	ws, _ := ops.GetWorkspace(ctx)
	for _, d := range ws.Databases {
		if d.ID == col.ID && d.ParseSystemProps().EffectiveRecordLayout() != model.RecordLayoutTopInline {
			t.Fatalf("desktop Database.ParseSystemProps() did not read top_inline from %s", d.SystemPropsJSON)
		}
	}

	// Move back into folder, soft-delete folder & collection, restore collection -> falls back to root cleanly.
	_, err = ops.UpdateCollection(ctx, col.ID, noteops.UpdateDatabaseInput{Folder: &folder.Path})
	if err != nil {
		t.Fatalf("move collection back to folder: %v", err)
	}
	if _, err := ops.DeleteCollection(ctx, col.ShortID, false); err != nil {
		t.Fatalf("soft-delete collection: %v", err)
	}
	if afterDel, _ := ops.ListCollections(ctx, false, false); len(afterDel) != 0 {
		t.Fatalf("expected 0 active standalone collections after soft delete, got %d", len(afterDel))
	}
	restoredCol, err := ops.RestoreCollection(ctx, "engineering tracker")
	if err != nil || restoredCol.DeletedAt != nil {
		t.Fatalf("RestoreCollection failed: %v %+v", err, restoredCol)
	}

	// 2. Add ALL 12 property types + test 3-state visibility & default status options!
	propSpecs := []noteops.CreateCollectionPropertyInput{
		{Name: "Summary", Type: "text", Visibility: model.PropVisibilityAlwaysShow},
		{Name: "Points", Type: "number", Visibility: model.PropVisibilityHideWhenEmpty},
		{Name: "Priority", Type: "select", Options: []noteops.CollectionPropertyOption{{Label: "Low", Color: "slate"}, {Label: "High", Color: "rose"}}},
		{Name: "Area", Type: "multi_select", Options: []noteops.CollectionPropertyOption{{Label: "CLI", Color: "blue"}, {Label: "MCP", Color: "purple"}}},
		{Name: "Status", Type: "status"}, // Omitted options -> must auto-populate Not started / In progress / Done!
		{Name: "Target Date", Type: "date"},
		{Name: "Shipped", Type: "checkbox"},
		{Name: "Spec URL", Type: "url", Visibility: model.PropVisibilityAlwaysHide},
		{Name: "Owner Email", Type: "email"},
		{Name: "Oncall Phone", Type: "phone"},
		{Name: "Created At", Type: "created_time"},
		{Name: "Last Edited", Type: "last_edited_time"},
	}
	for _, spec := range propSpecs {
		p, err := ops.CreateCollectionProperty(ctx, "Engineering Tracker", spec)
		if err != nil {
			t.Fatalf("CreateCollectionProperty(%s, %s): %v", spec.Name, spec.Type, err)
		}
		if spec.Type == "status" {
			if len(p.Options) != 3 || p.Options[0].Label != "Not started" || p.Options[1].Label != "In progress" || p.Options[2].Label != "Done" {
				t.Fatalf("expected default 3 status options, got %+v", p.Options)
			}
		}
		if spec.Type == "last_edited_time" && p.Type != model.PropTypeUpdatedTime {
			t.Fatalf("expected last_edited_time normalized to desktop updated_time, got %q", p.Type)
		}
	}

	props, err := ops.ListCollectionProperties(ctx, col.ShortID)
	if err != nil || len(props) != 12 {
		t.Fatalf("expected 12 properties, got %d err=%v", len(props), err)
	}

	// Update property: add option "Medium" to Priority while preserving existing option IDs, and change visibility.
	hideEmpty := model.PropVisibilityHideWhenEmpty
	updPriority, err := ops.UpdateCollectionProperty(ctx, col.ID, "priority", noteops.UpdateCollectionPropertyInput{
		AddOptions: []noteops.CollectionPropertyOption{{Label: "Medium", Color: "amber"}},
		Visibility: &hideEmpty,
	})
	if err != nil {
		t.Fatalf("UpdateCollectionProperty priority: %v", err)
	}
	if len(updPriority.Options) != 3 || updPriority.Visibility != model.PropVisibilityHideWhenEmpty {
		t.Fatalf("unexpected updated priority property: %+v", updPriority)
	}

	// 3. Create Records exercising all editable property types (and verify computed timestamps are rejected on write, present on read).
	_, badErr := ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title:      "Bad Timestamp Write",
		Properties: map[string]any{"Created At": "2026-01-01"},
	})
	if !noteops.IsBadRequest(badErr) {
		t.Fatalf("expected BadRequestError when writing to read-only created_time, got %v", badErr)
	}

	rec1, err := ops.CreateCollectionRecord(ctx, "Engineering Tracker", noteops.CreateCollectionRecordInput{
		Title:   "Collections CLI",
		Content: "## Scope\nFull CLI support",
		Properties: map[string]any{
			"Summary":      "Build mote collection subcommands",
			"Points":       8,
			"Priority":     "High",
			"Area":         []string{"CLI"},
			"Status":       "In progress",
			"Target Date":  "2026-06-01",
			"Shipped":      false,
			"Spec URL":     "https://example.com/cli",
			"Owner Email":  "cli@example.com",
			"Oncall Phone": "+1-555-0101",
		},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord rec1: %v", err)
	}
	if rec1.Properties["Status"] != "In progress" || rec1.Properties["Points"] != float64(8) || rec1.Properties["Shipped"] != false {
		t.Fatalf("unexpected rec1 properties: %#v", rec1.Properties)
	}
	if rec1.Properties["Created At"] == "" || rec1.Properties["Last Edited"] == "" {
		t.Fatalf("expected computed timestamp properties populated on rec1: %#v", rec1.Properties)
	}

	rec2, err := ops.CreateCollectionRecord(ctx, col.ShortID, noteops.CreateCollectionRecordInput{
		Title: "Collections MCP",
		Properties: map[string]any{
			"Summary":     "Expose MCP tools and resources",
			"Points":      13,
			"Priority":    "High",
			"Area":        "CLI,MCP",
			"Status":      "Done",
			"Target Date": "2026-05-20",
			"Shipped":     true,
		},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord rec2: %v", err)
	}

	rec3, err := ops.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{
		Title: "Backlog Polish",
		Properties: map[string]any{
			"Points":   3,
			"Priority": "Low",
			"Status":   "Not started",
			"Shipped":  false,
		},
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord rec3: %v", err)
	}

	// Atomic set + unset on rec3
	rec3Updated, err := ops.UpdateCollectionRecordValues(
		ctx,
		"Engineering Tracker",
		"backlog polish",
		map[string]any{"Points": 5, "Area": []string{"MCP", "Docs"}}, // "Docs" auto-creates option on Area!
		[]string{"Priority"},
	)
	if err != nil {
		t.Fatalf("UpdateCollectionRecordValues: %v", err)
	}
	if rec3Updated.Properties["Points"] != float64(5) {
		t.Fatalf("expected Points=5, got %v", rec3Updated.Properties["Points"])
	}
	if _, stillSet := rec3Updated.Properties["Priority"]; stillSet {
		t.Fatalf("expected Priority unset, got %#v", rec3Updated.Properties)
	}
	areaSlice, _ := rec3Updated.Properties["Area"].([]string)
	if !slices.Equal(areaSlice, []string{"MCP", "Docs"}) {
		t.Fatalf("expected Area=[MCP Docs], got %#v", rec3Updated.Properties["Area"])
	}

	// 4. Custom Views: Board + Gallery + List, Filter & Sort evaluation, Duplicate, Reorder, Last-View Delete Guard!
	boardView, err := ops.CreateCollectionView(ctx, col.ID, noteops.CreateCollectionViewInput{
		Name:     "High Priority Board",
		ViewType: "board",
		GroupBy:  "Status",
		Filters: []noteops.CollectionViewFilterRule{
			{PropID: "Priority", Op: "is", Value: "High"},
			{PropID: "Points", Op: "gte", Value: "8"},
		},
		Sorts: []noteops.CollectionViewSortRule{
			{PropID: "Points", Dir: "desc"},
		},
		VisibleProps: &[]string{"Status", "Points", "Area"},
	})
	if err != nil {
		t.Fatalf("CreateCollectionView board: %v", err)
	}
	// Verify desktop filter_json schema {"groupBy":"<statusPropID>","match":"and","rules":[{"id":...,"prop":...,"op":...,"value":...}]}
	var rawFilterObj map[string]any
	if err := json.Unmarshal([]byte(boardView.FilterJSON), &rawFilterObj); err != nil {
		t.Fatalf("unmarshal FilterJSON: %v", err)
	}
	if rawFilterObj["groupBy"] == "" || rawFilterObj["match"] != "and" {
		t.Fatalf("expected desktop groupBy + match in FilterJSON, got %s", boardView.FilterJSON)
	}
	if len(boardView.VisibleProps) != 3 {
		t.Fatalf("expected 3 visible props, got %+v", boardView.VisibleProps)
	}

	// Evaluate boardView via ListCollectionRecords -> should match rec2 (Points=13) then rec1 (Points=8), excluding rec3!
	filteredRes, err := ops.ListCollectionRecords(ctx, "Engineering Tracker", "high priority board", 50, 0)
	if err != nil {
		t.Fatalf("ListCollectionRecords with view: %v", err)
	}
	if filteredRes.Total != 2 || filteredRes.Records[0].ID != rec2.ID || filteredRes.Records[1].ID != rec1.ID {
		t.Fatalf("expected [rec2(13), rec1(8)] from filtered+sorted view, got total=%d records=%+v", filteredRes.Total, filteredRes.Records)
	}

	// Create Gallery and List views, Duplicate, and Reorder!
	galleryView, err := ops.CreateCollectionView(ctx, col.ID, noteops.CreateCollectionViewInput{
		Name:     "Shipped Gallery",
		ViewType: "gallery",
		Filters:  []noteops.CollectionViewFilterRule{{PropID: "Shipped", Op: "checked"}},
	})
	if err != nil {
		t.Fatalf("CreateCollectionView gallery: %v", err)
	}
	shippedRes, err := ops.ListCollectionRecords(ctx, col.ID, galleryView.ID, 50, 0)
	if err != nil || shippedRes.Total != 1 || shippedRes.Records[0].ID != rec2.ID {
		t.Fatalf("expected 1 shipped record (rec2), got %+v err=%v", shippedRes, err)
	}

	dupView, err := ops.DuplicateCollectionView(ctx, col.ID, boardView.ShortID, "Board Copy")
	if err != nil || dupView.Name != "Board Copy" || dupView.GroupBy != boardView.GroupBy || len(dupView.Filters) != 2 {
		t.Fatalf("DuplicateCollectionView failed: err=%v view=%+v", err, dupView)
	}

	reordered, err := ops.ReorderCollectionViews(ctx, col.ID, []string{"Shipped Gallery", "Board Copy", "High Priority Board", "Table"})
	if err != nil || len(reordered) != 4 || reordered[0].Name != "Shipped Gallery" || reordered[3].Name != "Table" {
		t.Fatalf("ReorderCollectionViews failed: err=%v views=%+v", err, reordered)
	}

	// Delete 3 views -> allowed; deleting the 4th (last remaining) view -> rejected with BadRequestError!
	for _, vName := range []string{"Board Copy", "Shipped Gallery", "High Priority Board"} {
		if _, err := ops.DeleteCollectionView(ctx, col.ID, vName, false); err != nil {
			t.Fatalf("DeleteCollectionView(%s): %v", vName, err)
		}
	}
	if _, err := ops.DeleteCollectionView(ctx, col.ID, "Table", false); !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequestError when deleting last remaining view, got %v", err)
	}

	// Delete property & record, then permanently delete embedded collection.
	if _, err := ops.DeleteCollectionProperty(ctx, col.ID, "Oncall Phone", true); err != nil {
		t.Fatalf("DeleteCollectionProperty: %v", err)
	}
	if _, err := ops.DeleteCollectionRecord(ctx, col.ID, rec3.ShortID, false); err != nil {
		t.Fatalf("DeleteCollectionRecord: %v", err)
	}
	allRecs, err := ops.ListCollectionRecords(ctx, col.ID, "", 50, 0)
	if err != nil || allRecs.Total != 2 {
		t.Fatalf("expected 2 active records remaining, got %+v err=%v", allRecs, err)
	}

	if _, err := ops.DeleteCollection(ctx, embCol.ID, true); err != nil {
		t.Fatalf("permanent DeleteCollection: %v", err)
	}
	if _, err := ops.GetCollection(ctx, embCol.ID); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after permanent delete, got %v", err)
	}
}
