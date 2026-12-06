package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestDeleteSelectOptionPreservesRemainingClearsAllRowsAndUndoRestores(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Select Delete Regression",
		Template: "blank",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dbID := col.ID

	opts := []collectionPropDraftOption{
		{ID: "opt-todo", Label: "Todo", Color: "slate"},
		{ID: "opt-doing", Label: "Doing", Color: "blue"},
		{ID: "opt-done", Label: "Done", Color: "green"},
	}
	cfg := encodePropertyConfig(opts, model.PropVisibilityAlwaysShow, true)
	prop, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Stage",
		Type:       "select",
		ConfigJSON: cfg,
	})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}

	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row 1", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote r1: %v", err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row 2", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote r2: %v", err)
	}
	r3, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row 3", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote r3: %v", err)
	}

	doingVJ := `"opt-doing"`
	doneVJ := `"opt-done"`
	for _, nid := range []string{r1.ID, r2.ID} {
		if _, err := fx.ops.SetNotePropertyValue(ctx, nid, prop.ID, noteops.SetPropertyValueInput{
			ValueType: "select",
			ValueJSON: &doingVJ,
		}); err != nil {
			t.Fatalf("SetNotePropertyValue(%s): %v", nid, err)
		}
	}
	if _, err := fx.ops.SetNotePropertyValue(ctx, r3.ID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: "select",
		ValueJSON: &doneVJ,
	}); err != nil {
		t.Fatalf("SetNotePropertyValue(r3): %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	findProp := func() model.PropertyDefinition {
		t.Helper()
		for _, p := range fx.st.Snapshot().Properties {
			if p.ID == prop.ID {
				return p
			}
		}
		t.Fatalf("property %s not found in snapshot", prop.ID)
		return model.PropertyDefinition{}
	}
	cellVal := func(noteID string) string {
		for _, pv := range fx.st.Snapshot().PropertyValues {
			if pv.DeletedAt == nil && pv.NoteID == noteID && pv.PropertyID == prop.ID {
				v, _ := decodeCellRawValue("select", pv.ValueJSON)
				return v
			}
		}
		return ""
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.OpenCollection(dbID)
	tt.Frame()

	// Delete "Doing" while opened on r1; remaining options must stay AND r2 must also be cleared.
	fx.app.deleteCollectionOptionWithUndo(findProp(), opts, opts[1], r1.ID, nil, "opt-doing")
	tt.Frame()

	gotOpts := parsePropertyOptionsOrdered(findProp().ConfigJSON)
	if len(gotOpts) != 2 || gotOpts[0].ID != "opt-todo" || gotOpts[1].ID != "opt-done" {
		t.Fatalf("expected remaining select options [opt-todo, opt-done], got %+v", gotOpts)
	}
	if v := cellVal(r1.ID); v != "" {
		t.Fatalf("expected r1 cleared after option delete, got %q", v)
	}
	if v := cellVal(r2.ID); v != "" {
		t.Fatalf("expected r2 cleared after option delete, got %q", v)
	}
	if v := cellVal(r3.ID); v != "opt-done" {
		t.Fatalf("expected r3 untouched (opt-done), got %q", v)
	}

	// Click Undo toast: all 3 options AND both r1 and r2 must be restored.
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	restoredOpts := parsePropertyOptionsOrdered(findProp().ConfigJSON)
	if len(restoredOpts) != 3 {
		t.Fatalf("expected 3 restored select options, got %+v", restoredOpts)
	}
	if v := cellVal(r1.ID); v != "opt-doing" {
		t.Fatalf("expected r1 restored to opt-doing, got %q", v)
	}
	if v := cellVal(r2.ID); v != "opt-doing" {
		t.Fatalf("expected r2 restored to opt-doing, got %q", v)
	}
	if v := cellVal(r3.ID); v != "opt-done" {
		t.Fatalf("expected r3 still opt-done, got %q", v)
	}
}

func TestSidePeekPreservesUnsavedOnFlushErrorAndResetsOnLoadError(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Peek Error Handling",
		Template: "blank",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dbID := col.ID
	body := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Secret previous body"}]}]}`)
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "First Record",
		DatabaseID:  &dbID,
		ContentJSON: body,
	})
	if err != nil {
		t.Fatalf("CreateNote r1: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.OpenCollection(dbID)
	tt.Frame()
	fx.app.openCollectionSidePeek(r1.ID, false)
	tt.Frame()

	// Hard-delete r1 so save fails; Side-Peek must stay open, remain dirty, and show Unsaved badge.
	if _, err := fx.ops.DeleteNote(ctx, r1.ID, true); err != nil {
		t.Fatalf("hard delete r1: %v", err)
	}
	cs := fx.app.colState()
	cs.peekTitle = "Unsaved title edit"
	cs.peekDirty = true
	if ok := fx.app.flushPeekNote(); ok {
		t.Fatalf("expected flushPeekNote() == false after hard delete")
	}
	if !cs.peekDirty {
		t.Fatalf("expected peekDirty to stay true on save error")
	}
	if handled := fx.app.closeCollectionDialogsOrPeek(); !handled {
		t.Fatalf("expected closeCollectionDialogsOrPeek() to consume Esc when peek is open")
	}
	if cs.peekNoteID != r1.ID {
		t.Fatalf("expected Side-Peek to remain open on save failure, got peekNoteID=%q", cs.peekNoteID)
	}
	tt.Frame()
	if !tt.HasText("Unsaved") {
		t.Fatalf("expected subtle Unsaved indicator while peekDirty is true; texts=%v", tt.Texts())
	}

	// Simulate loading a missing record after r1: previous title/content must NOT remain rendered.
	cs.peekDirty = false
	cs.peekLoadedID = ""
	cs.peekLoadFailedID = ""
	cs.peekNoteID = "missing-note-id"
	fx.app.ensurePeekNoteLoaded("missing-note-id")
	if cs.peekLoadedID != "" {
		t.Fatalf("expected empty peekLoadedID on load error, got %q", cs.peekLoadedID)
	}
	if cs.peekTitle != "" {
		t.Fatalf("expected reset peekTitle on load error, got %q", cs.peekTitle)
	}
	if strings.Contains(string(cs.peekContentJSON), "Secret previous body") {
		t.Fatalf("expected previous record body cleared on load error, got %s", string(cs.peekContentJSON))
	}
	tt.Frame()
	if !tt.HasText("Failed to load record") {
		t.Fatalf("expected ToastError 'Failed to load record'; texts=%v", tt.Texts())
	}
}

func TestHasOpenCollectionPopoverGuardsTagEditorAndCommentsDrawer(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	if fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected no open popover initially")
	}
	fx.app.commentsDrawerOpen = true
	if !fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected hasOpenCollectionPopover() == true when commentsDrawerOpen is true")
	}
	fx.app.commentsDrawerOpen = false

	fx.app.startNoteTagEditing("note-123")
	if !fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected hasOpenCollectionPopover() == true when note tag editor is open")
	}
	fx.app.closeNoteTagEditor()
	if fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected hasOpenCollectionPopover() == false after closing note tag editor")
	}
}

func TestDismissTopCollectionPopoverLayeredAndClearsPropsTargetBlock(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	cs := fx.app.colState()

	// 1. Color swatch picker closes before Property Editor.
	cs.propEditorOpen = true
	cs.propColorPickerOptID = "opt-1"
	if !fx.app.dismissTopCollectionPopover() {
		t.Fatalf("expected first dismiss to close color swatch picker")
	}
	if cs.propColorPickerOptID != "" || !cs.propEditorOpen {
		t.Fatalf("expected only color picker closed; opt=%q editor=%v", cs.propColorPickerOptID, cs.propEditorOpen)
	}
	if !fx.app.dismissTopCollectionPopover() {
		t.Fatalf("expected second dismiss to close property editor")
	}
	if cs.propEditorOpen {
		t.Fatalf("expected property editor closed on second dismiss")
	}

	// 2. Filter date picker -> filter sub-picker -> filter popover.
	cs.filterOpen = true
	cs.filterSubPickerRuleID = "r1"
	cs.filterSubPickerKind = "field"
	cs.datePickerOpen = true
	cs.datePickerKind = "filter"
	if !fx.app.dismissTopCollectionPopover() || cs.datePickerOpen || !cs.filterOpen || cs.filterSubPickerRuleID != "r1" {
		t.Fatalf("expected only date picker closed first")
	}
	if !fx.app.dismissTopCollectionPopover() || cs.filterSubPickerRuleID != "" || cs.filterSubPickerKind != "" || !cs.filterOpen {
		t.Fatalf("expected only filter sub-picker closed second")
	}
	if !fx.app.dismissTopCollectionPopover() || cs.filterOpen {
		t.Fatalf("expected filter popover closed third")
	}

	// 3. Sort sub-picker closes before Sort popover.
	cs.sortOpen = true
	cs.sortSubPickerIdx = 0
	if !fx.app.dismissTopCollectionPopover() || cs.sortSubPickerIdx != -1 || !cs.sortOpen {
		t.Fatalf("expected only sort sub-picker closed first")
	}
	if !fx.app.dismissTopCollectionPopover() || cs.sortOpen {
		t.Fatalf("expected sort popover closed second")
	}

	// 4. closeCollectionPopovers clears propsTargetBlock alongside propsMenuOpen.
	cs.propsMenuOpen = true
	cs.propsTargetBlock = "embed-block-42"
	if !fx.app.closeCollectionPopovers() {
		t.Fatalf("expected closeCollectionPopovers() == true")
	}
	if cs.propsMenuOpen || cs.propsTargetBlock != "" {
		t.Fatalf("expected propsMenuOpen=false and propsTargetBlock=\"\", got open=%v block=%q", cs.propsMenuOpen, cs.propsTargetBlock)
	}
}

func TestCellNumberAndURLValidation(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Validation Specs",
		Template: "blank",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dbID := col.ID
	numProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Amount",
		Type:       "number",
	})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	readNum := func() string {
		for _, pv := range fx.st.Snapshot().PropertyValues {
			if pv.DeletedAt == nil && pv.NoteID == rec.ID && pv.PropertyID == numProp.ID {
				return strings.TrimSpace(pv.ValueJSON)
			}
		}
		return ""
	}

	fx.app.saveCollectionCellValue(rec.ID, *numProp, "42.5", false)
	if got := readNum(); got != "42.5" {
		t.Fatalf("expected 42.5 saved, got %q", got)
	}

	for _, bad := range []string{"abc", "NaN", "nan", "Inf", "+Inf", "-Infinity"} {
		fx.app.saveCollectionCellValue(rec.ID, *numProp, bad, false)
		if got := readNum(); got != "42.5" {
			t.Fatalf("expected invalid number %q rejected and 42.5 preserved, got %q", bad, got)
		}
	}

	// Clearing number saves null.
	fx.app.saveCollectionCellValue(rec.ID, *numProp, "   ", false)
	if got := readNum(); got != "null" {
		t.Fatalf("expected cleared number to save null, got %q", got)
	}

	// normalizeOpenableURL whitelist check.
	rejected := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"FILE://localhost/etc/passwd",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"ftp://example.com/file",
		"mailto:",
		"tel:   ",
		"https://",
		"https://example.com/has space",
	}
	for _, raw := range rejected {
		if got := normalizeOpenableURL(raw); got != "" {
			t.Fatalf("expected normalizeOpenableURL(%q) == \"\", got %q", raw, got)
		}
	}
	accepted := map[string]string{
		"https://example.com/docs": "https://example.com/docs",
		"http://localhost:8080/x":  "http://localhost:8080/x",
		"example.com/path":         "https://example.com/path",
		"localhost:3000":           "https://localhost:3000",
		"mailto:hi@example.com":    "mailto:hi@example.com",
		"tel:+15551234":            "tel:+15551234",
	}
	for raw, want := range accepted {
		if got := normalizeOpenableURL(raw); got != want {
			t.Fatalf("normalizeOpenableURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestHomeBatchMoveToFolderSupportsUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	fA, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Folder A"})
	if err != nil {
		t.Fatalf("CreateFolder A: %v", err)
	}
	fB, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Folder B"})
	if err != nil {
		t.Fatalf("CreateFolder B: %v", err)
	}
	faID := fA.ID
	fbID := fB.ID
	n, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Movable Note", FolderID: &faID})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.OpenHome()
	tt.Frame()

	item := homeGalleryItem{
		Kind: homeItemDoc,
		Key:  "note:" + n.ID,
		Doc: state.DocItem{
			Kind:     state.DocKindNote,
			ID:       n.ID,
			Title:    n.Title,
			FolderID: &faID,
		},
	}
	fx.app.batchMoveHomeItemsToFolder([]homeGalleryItem{item}, &fbID)
	tt.Frame()

	moved, ok := fx.st.FindNote(n.ID)
	if !ok || moved.FolderID == nil || *moved.FolderID != fbID {
		t.Fatalf("expected note moved to Folder B (%s), got %+v", fbID, moved.FolderID)
	}

	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after batchMoveHomeItemsToFolder: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	restored, ok := fx.st.FindNote(n.ID)
	if !ok || restored.FolderID == nil || *restored.FolderID != faID {
		t.Fatalf("expected note restored to Folder A (%s), got %+v", faID, restored.FolderID)
	}
}
