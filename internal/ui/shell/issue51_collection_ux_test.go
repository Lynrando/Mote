package shell

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
)

func TestIssue51SidePeekOverlaySafetyRecordAndTemplate(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	contentOn := true
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:           "Overlay Safety Specs",
		Template:       "blank",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dbID := col.ID

	// Seed a record containing both a paragraph and a 2x2 table so we can test Slash, Selection Toolbar, and Table menus inside Record Side-Peek.
	docWithTable := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Alpha body line"}]},{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Col A"}]}]},{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Col B"}]}]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Val 1"}]}]},{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Val 2"}]}]}]}]}]}`)
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Record With Overlays",
		DatabaseID:  &dbID,
		ContentJSON: docWithTable,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	tpl, err := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:        "Spec Template",
		ContentJSON: docWithTable,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1400, 880, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// --- Part A: Record Side-Peek ---
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	tt.Frame()

	cs := fx.app.colState()
	if cs.peekNoteID != rec.ID {
		t.Fatalf("expected Record Side-Peek open for %s, got %q", rec.ID, cs.peekNoteID)
	}
	peekEd, ok := fx.app.peekEditor.(*editor.BlockEditor)
	if !ok || peekEd == nil {
		t.Fatalf("expected concrete *editor.BlockEditor on peekEditor")
	}

	// 1. Open Slash menu inside Record Side-Peek -> HasOpenOverlay() == true -> clicking Slash item keeps Side-Peek open!
	focusEditorStart(fx.app.peekEditor)
	tt.Frame()
	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if !peekEd.HasOpenOverlay() {
		t.Fatalf("expected Slash menu open inside Record Side-Peek (HasOpenOverlay == true)")
	}
	if !fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected hasOpenCollectionPopover() == true while BlockEditor Slash overlay is open")
	}
	// Esc dismisses ONLY the Slash menu and keeps Record Side-Peek open!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if peekEd.HasOpenOverlay() {
		t.Fatalf("expected Esc to close Slash menu inside Side-Peek")
	}
	if cs.peekNoteID != rec.ID {
		t.Fatalf("expected Record Side-Peek to stay open after Esc dismissed Slash menu")
	}

	// Re-open Slash menu (backspace the literal '/' first so a fresh '/' triggers slash menu) and click "Heading 2" -> overlay closes, OverlayInteractedThisFrame prevents drawer close!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if !peekEd.HasOpenOverlay() {
		t.Fatalf("expected Slash menu re-opened")
	}
	if err := tt.Click("Heading 2"); err != nil {
		t.Fatalf("click Heading 2 in Slash menu inside Record Side-Peek: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if cs.peekNoteID != rec.ID {
		t.Fatalf("clicking Slash menu item closed Record Side-Peek! peekNoteID=%q", cs.peekNoteID)
	}

	// 2. Selection toolbar formatting click inside Record Side-Peek keeps drawer open!
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Bold"); err != nil {
		t.Fatalf("click Bold on Selection Toolbar inside Record Side-Peek: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if cs.peekNoteID != rec.ID {
		t.Fatalf("clicking Selection Toolbar Bold closed Record Side-Peek!")
	}

	// 3. Table row/column menu click inside Record Side-Peek keeps drawer open!
	if cellRect, ok := tt.Find("Val 1"); ok {
		tt.ClickAt(cellRect.X+cellRect.W/2, cellRect.Y+cellRect.H/2)
		tt.Frame()
		tt.Frame()
		if err := tt.Click("Row options"); err == nil {
			tt.Frame()
			tt.Frame()
			if !peekEd.HasOpenOverlay() {
				t.Fatalf("expected Table row options overlay open inside Record Side-Peek")
			}
			if err := tt.Click("Insert below"); err != nil {
				t.Fatalf("click Insert below in Table row menu: %v (texts=%v)", err, tt.Texts())
			}
			tt.Frame()
			tt.Frame()
			if cs.peekNoteID != rec.ID {
				t.Fatalf("clicking Table menu item closed Record Side-Peek!")
			}
		}
	}

	// 4. Genuine click outside Record Side-Peek (when NO overlay is open) closes Side-Peek cleanly!
	tt.ClickAt(320, 420)
	tt.Frame()
	tt.Frame()
	if cs.peekNoteID != "" {
		t.Fatalf("expected clicking backdrop outside Record Side-Peek to close drawer, still %q", cs.peekNoteID)
	}

	// --- Part B: Template Side-Peek ---
	fx.app.openCollectionTemplateEditor(col.ID, tpl.ID, false)
	tt.Frame()
	tt.Frame()
	if cs.editingTemplateID != tpl.ID {
		t.Fatalf("expected Template Side-Peek open for %s, got %q", tpl.ID, cs.editingTemplateID)
	}

	// 1. Slash menu click inside Template Side-Peek keeps Template Side-Peek open!
	focusEditorStart(fx.app.peekEditor)
	tt.Frame()
	tt.Type("/bullet")
	tt.Frame()
	tt.Frame()
	if !peekEd.HasOpenOverlay() || !fx.app.hasOpenCollectionPopover() {
		t.Fatalf("expected Slash menu open inside Template Side-Peek")
	}
	if err := tt.Click("Bulleted list"); err != nil {
		t.Fatalf("click Bulleted list in Slash menu inside Template Side-Peek: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if cs.editingTemplateID != tpl.ID {
		t.Fatalf("clicking Slash menu item closed Template Side-Peek! editingTemplateID=%q", cs.editingTemplateID)
	}

	// 2. Selection toolbar click inside Template Side-Peek keeps Template Side-Peek open!
	tt.Type("Template bullet item")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Italic"); err != nil {
		t.Fatalf("click Italic on Selection Toolbar inside Template Side-Peek: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if cs.editingTemplateID != tpl.ID {
		t.Fatalf("clicking Selection Toolbar Italic closed Template Side-Peek!")
	}

	// 3. Table row menu click inside Template Side-Peek keeps Template Side-Peek open!
	if cellRect, ok := tt.Find("Val 1"); ok {
		tt.ClickAt(cellRect.X+cellRect.W/2, cellRect.Y+cellRect.H/2)
		tt.Frame()
		tt.Frame()
		if err := tt.Click("Row options"); err == nil {
			tt.Frame()
			tt.Frame()
			if !peekEd.HasOpenOverlay() {
				t.Fatalf("expected Table row options overlay open inside Template Side-Peek")
			}
			if err := tt.Click("Insert below"); err != nil {
				t.Fatalf("click Insert below in Table row menu inside Template Side-Peek: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if cs.editingTemplateID != tpl.ID {
				t.Fatalf("clicking Table menu item closed Template Side-Peek!")
			}
		}
	}
}

func TestIssue51MultiSelectAndSelectKeyboardFlow(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Keyboard Select Matrix",
		Template: "blank",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	msProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Labels",
		Type:       "multi_select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"opt_todo","label":"Not Started","color":"slate"},{"id":"opt_prog","label":"In Progress","color":"blue"},{"id":"opt_done","label":"Done","color":"green"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	selProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Priority",
		Type:       "select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"p_low","label":"Low","color":"slate"},{"id":"p_med","label":"Medium","color":"amber"},{"id":"p_high","label":"High","color":"rose"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Keyboard Row",
		DatabaseID: &dbID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Multi-Select: partial query "prog" + Enter MUST select "In Progress" and NEVER create a garbage "prog" option!
	if err := tt.Click("Select Labels " + rec.ID); err != nil {
		t.Fatalf("open Multi-Select popover: %v", err)
	}
	tt.Frame()
	tt.Type("prog")
	tt.Frame()
	if !tt.HasText(`Create "prog"`) {
		t.Fatalf("expected explicit '+ Create \"prog\"' option row at bottom; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	snap := fx.st.Snapshot()
	var updatedMS model.PropertyDefinition
	for _, p := range collectionPropsForDB(snap, col.ID) {
		if p.ID == msProp.ID {
			updatedMS = p
		}
	}
	msOpts := parsePropertyOptionsOrdered(updatedMS.ConfigJSON)
	if len(msOpts) != 3 {
		t.Fatalf("pressing Enter on partial query 'prog' MUST NOT mint a new 'prog' tag! got options=%+v", msOpts)
	}
	vals := buildPropValueMap(snap)
	selectedIDs := decodeMultiSelectIDs(vals[rec.ID][msProp.ID].ValueJSON)
	if len(selectedIDs) != 1 || selectedIDs[0] != "opt_prog" {
		t.Fatalf("expected 'In Progress' (opt_prog) selected on Enter, got %v", selectedIDs)
	}

	// 2. Multi-Select: Arrow down to highlight "+ Create \"prog\"" and press Enter -> NOW explicitly creates "prog"!
	tt.Type("prog")
	tt.Frame()
	tt.Key(0, ui.KeyDown) // index 0 ("In Progress") -> index 1 ("+ Create \"prog\"")
	tt.Frame()
	if fx.app.colState().multiSelectActiveIdx != 1 {
		t.Fatalf("expected ↓ to advance multiSelectActiveIdx to 1 (Create row), got %d", fx.app.colState().multiSelectActiveIdx)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	snap = fx.st.Snapshot()
	for _, p := range collectionPropsForDB(snap, col.ID) {
		if p.ID == msProp.ID {
			updatedMS = p
		}
	}
	msOpts = parsePropertyOptionsOrdered(updatedMS.ConfigJSON)
	if len(msOpts) != 4 || msOpts[3].Label != "prog" {
		t.Fatalf("expected explicit arrow-down + Enter on Create row to create 'prog', got %+v", msOpts)
	}

	// 3. Multi-Select: Arrow ↑ / ↓ navigation on empty query toggles highlighted option ("Done") cleanly!
	tt.Key(0, ui.KeyDown) // 0 -> 1
	tt.Frame()
	tt.Key(0, ui.KeyDown) // 1 -> 2 ("Done")
	tt.Frame()
	tt.Key(0, ui.KeyUp) // 2 -> 1
	tt.Frame()
	tt.Key(0, ui.KeyDown) // 1 -> 2 ("Done")
	tt.Frame()
	if fx.app.colState().multiSelectActiveIdx != 2 {
		t.Fatalf("expected multiSelectActiveIdx == 2 (Done), got %d", fx.app.colState().multiSelectActiveIdx)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	selectedAfterArrow := decodeMultiSelectIDs(buildPropValueMap(fx.st.Snapshot())[rec.ID][msProp.ID].ValueJSON)
	foundDone := false
	for _, id := range selectedAfterArrow {
		if id == "opt_done" {
			foundDone = true
		}
	}
	if !foundDone {
		t.Fatalf("expected Enter on arrow-highlighted 'Done' to select opt_done, got %v", selectedAfterArrow)
	}
	fx.app.closeCollectionPopovers()
	tt.Frame()

	// 4. Select popover: partial query "hi" + Enter selects "High" without creating "hi", and ↓/↑ picks options!
	if err := tt.Click("Select Priority " + rec.ID); err != nil {
		t.Fatalf("open Select popover: %v", err)
	}
	tt.Frame()
	tt.Type("hi")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	snap = fx.st.Snapshot()
	vals = buildPropValueMap(snap)
	if gotPrio, _ := decodeCellRawValue("select", vals[rec.ID][selProp.ID].ValueJSON); gotPrio != "p_high" {
		t.Fatalf("expected partial query 'hi' + Enter in Select popover to select 'High' (p_high), got %q", gotPrio)
	}
	for _, p := range collectionPropsForDB(snap, col.ID) {
		if p.ID == selProp.ID {
			if gotOpts := parsePropertyOptionsOrdered(p.ConfigJSON); len(gotOpts) != 3 {
				t.Fatalf("Select partial query 'hi' must NOT create a garbage 'hi' option; got %+v", gotOpts)
			}
		}
	}

	// Re-open Select popover, press ↓ once (index 1 = Medium), press Enter -> sets Medium!
	if err := tt.Click("Select Priority " + rec.ID); err != nil {
		t.Fatalf("re-open Select popover: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if gotPrio, _ := decodeCellRawValue("select", buildPropValueMap(fx.st.Snapshot())[rec.ID][selProp.ID].ValueJSON); gotPrio != "p_med" {
		t.Fatalf("expected ↓ + Enter in Select popover to pick 'Medium' (p_med), got %q", gotPrio)
	}
}

func TestIssue51VisualCalendarDatePickerCellTemplateAndFilter(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Release Calendar",
		Template: "tasks", // includes "Due Date" (date)
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Ship Beta", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Ship GA", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name: "Milestone Template",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	var dueProp model.PropertyDefinition
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), col.ID) {
		if p.Type == "date" {
			dueProp = p
			break
		}
	}
	if dueProp.ID == "" {
		t.Fatalf("expected date property in tasks template")
	}

	// Pre-seed r2 with a far future date so we can test date filter accurately later.
	fx.app.saveCollectionCellValue(r2.ID, dueProp, "2027-06-20", false)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Collection Date Cell -> click opens Visual Calendar Date Picker!
	if err := tt.Click("Edit " + dueProp.Name + " " + r1.ID); err != nil {
		t.Fatalf("click Date cell: %v", err)
	}
	tt.Frame()
	cs := fx.app.colState()
	if !cs.datePickerOpen {
		t.Fatalf("expected Visual Calendar Date Picker open on Date cell click")
	}
	if !tt.HasText("Su") || !tt.HasText("Mo") || !tt.HasText("Today") || !tt.HasText("Clear") {
		t.Fatalf("expected weekday headers + Today + Clear in Date Picker; texts=%v", tt.Texts())
	}

	// Navigate next month & back via < and > buttons!
	startYear, startMonth := cs.datePickerYear, cs.datePickerMonth
	if err := tt.Click("Next month"); err != nil {
		t.Fatalf("click Next month: %v", err)
	}
	tt.Frame()
	expNext := time.Date(startYear, startMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, 1, 0)
	if cs.datePickerYear != expNext.Year() || cs.datePickerMonth != expNext.Month() {
		t.Fatalf("expected month advanced to %s %d, got %s %d", expNext.Month(), expNext.Year(), cs.datePickerMonth, cs.datePickerYear)
	}
	if err := tt.Click("Previous month"); err != nil {
		t.Fatalf("click Previous month: %v", err)
	}
	tt.Frame()
	if cs.datePickerYear != startYear || cs.datePickerMonth != startMonth {
		t.Fatalf("expected month returned to %s %d, got %s %d", startMonth, startYear, cs.datePickerMonth, cs.datePickerYear)
	}

	// Pick the 15th of the displayed month -> saves YYYY-MM-DD and closes cleanly!
	pickISO := time.Date(startYear, startMonth, 15, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	if err := tt.Click("Date " + pickISO); err != nil {
		t.Fatalf("click calendar day %s: %v", pickISO, err)
	}
	tt.Frame()
	if cs.datePickerOpen {
		t.Fatalf("expected Date Picker closed after selecting a day")
	}
	if got, _ := decodeCellRawValue("date", buildPropValueMap(fx.st.Snapshot())[r1.ID][dueProp.ID].ValueJSON); got != pickISO {
		t.Fatalf("expected r1 Due Date = %q, got %q", pickISO, got)
	}

	// Re-open Date Picker -> click "Today" -> sets today's date!
	if err := tt.Click("Edit " + dueProp.Name + " " + r1.ID); err != nil {
		t.Fatalf("re-open Date cell: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Today"); err != nil {
		t.Fatalf("click Today pill: %v", err)
	}
	tt.Frame()
	todayISO := time.Now().Format("2006-01-02")
	if got, _ := decodeCellRawValue("date", buildPropValueMap(fx.st.Snapshot())[r1.ID][dueProp.ID].ValueJSON); got != todayISO {
		t.Fatalf("expected Today pill to set %q, got %q", todayISO, got)
	}

	// Re-open Date Picker -> click "Clear" -> clears date!
	if err := tt.Click("Edit " + dueProp.Name + " " + r1.ID); err != nil {
		t.Fatalf("re-open Date cell for Clear: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click Clear button: %v", err)
	}
	tt.Frame()
	if got, _ := decodeCellRawValue("date", buildPropValueMap(fx.st.Snapshot())[r1.ID][dueProp.ID].ValueJSON); got != "" {
		t.Fatalf("expected Clear to empty date cell, got %q", got)
	}

	// Set r1 to 2026-05-10 via synced Date text input + Enter!
	if err := tt.Click("Edit " + dueProp.Name + " " + r1.ID); err != nil {
		t.Fatalf("re-open Date cell for manual input: %v", err)
	}
	tt.Frame()
	tt.Type("2026-05-10")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got, _ := decodeCellRawValue("date", buildPropValueMap(fx.st.Snapshot())[r1.ID][dueProp.ID].ValueJSON); got != "2026-05-10" {
		t.Fatalf("expected manual typed date '2026-05-10', got %q", got)
	}

	// 2. Date Filter Rule -> opens Visual Calendar Date Picker (keeps Filter popover open!) & filters rows cleanly!
	if err := tt.Click("Filter"); err != nil {
		t.Fatalf("open Filter popover: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter by: " + dueProp.Name); err != nil {
		t.Fatalf("click Filter by Due Date: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Filter date for " + dueProp.Name + ": Pick a date…"); err != nil {
		t.Fatalf("click Date filter rule button: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !cs.datePickerOpen || !cs.filterOpen {
		t.Fatalf("expected both Date Picker and Filter popover open, dp=%v flt=%v", cs.datePickerOpen, cs.filterOpen)
	}
	// Type 2026-05-10 and hit Enter inside filter Date Picker -> Filter popover remains open & only Ship Beta matches!
	tt.Type("2026-05-10")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cs.datePickerOpen || !cs.filterOpen {
		t.Fatalf("expected Date Picker closed and Filter popover still open after picking filter date, dp=%v flt=%v", cs.datePickerOpen, cs.filterOpen)
	}
	fx.app.closeCollectionPopovers()
	tt.Frame()
	if !tt.HasText("Ship Beta") || tt.HasText("Ship GA") {
		t.Fatalf("expected Date filter 2026-05-10 to keep only 'Ship Beta'; texts=%v", tt.Texts())
	}

	// 3. Template Side-Peek Date Default -> opens Visual Calendar Date Picker, keeps Template Side-Peek open, persists default!
	fx.app.openCollectionTemplateEditor(col.ID, tpl.ID, false)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Template property: " + dueProp.Name); err != nil {
		t.Fatalf("click Template Date property: %v", err)
	}
	tt.Frame()
	if !cs.datePickerOpen || cs.editingTemplateID != tpl.ID {
		t.Fatalf("expected Date Picker open inside Template Side-Peek")
	}
	if err := tt.Click("Today (fixed date)"); err != nil {
		t.Fatalf("click Today (fixed date) inside Template Date Picker: %v", err)
	}
	tt.Frame()
	if cs.editingTemplateID != tpl.ID {
		t.Fatalf("clicking Date Picker day inside Template Side-Peek must NOT close Template Side-Peek!")
	}
	savedTpl, err := fx.ops.GetCollectionTemplate(ctx, col.ID, tpl.ID)
	if err != nil {
		t.Fatalf("GetCollectionTemplate: %v", err)
	}
	if got := savedTpl.ResolvedProperties[dueProp.Name]; got != todayISO {
		t.Fatalf("expected template default Due Date = %q, got %v", todayISO, got)
	}
}

func TestIssue51TemplateVariableChipsLivePreviewAndLayoutThumbnails(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Design Docs",
		Template: "tasks",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbID := col.ID
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Layout Demo", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Empty templates popover shows tightened copy "No templates yet." (zero verbose helper sentence).
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open templates popover: %v", err)
	}
	tt.Frame()
	if !tt.HasText("No templates yet.") || tt.HasText("Create reusable records with pre-filled properties and content.") {
		t.Fatalf("expected concise 'No templates yet.' copy; texts=%v", tt.Texts())
	}

	// 2. Create template -> opens Template Side-Peek with concise placeholder, clickable variable chips, and live preview!
	if err := tt.Click("New template"); err != nil {
		t.Fatalf("click New template: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("Add template body blocks, headings, checklists, callouts, or press '/' for commands…") {
		t.Fatalf("legacy 84-char template placeholder must be replaced")
	}
	if !tt.HasText("@Today") || !tt.HasText("@Time") || !tt.HasText("@Now") || !tt.HasText("@Weekday") {
		t.Fatalf("expected clickable @Today/@Now/@Time/@Weekday variable chips below Title pattern; texts=%v", tt.Texts())
	}

	// Type prefix into Title pattern, click @Today chip, verify live resolved preview!
	if err := tt.Click("Template title pattern"); err != nil {
		t.Fatalf("click Template title pattern: %v", err)
	}
	tt.Frame()
	tt.Type("Feature Spec — ")
	tt.Frame()
	if err := tt.Click("@Today"); err != nil {
		t.Fatalf("click @Today variable chip: %v", err)
	}
	tt.Frame()
	cs := fx.app.colState()
	if cs.tplEditTitlePattern != "Feature Spec — @Today" {
		t.Fatalf("expected Title pattern 'Feature Spec — @Today', got %q", cs.tplEditTitlePattern)
	}
	wantPreview := "Feature Spec — " + time.Now().Format("2006-01-02")
	if !tt.HasText("Preview:") || !tt.HasText(wantPreview) {
		t.Fatalf("expected live resolved preview %q below chips; texts=%v", wantPreview, tt.Texts())
	}

	// Click @Weekday chip -> appends cleanly and updates live preview!
	if err := tt.Click("@Weekday"); err != nil {
		t.Fatalf("click @Weekday variable chip: %v", err)
	}
	tt.Frame()
	if !strings.Contains(cs.tplEditTitlePattern, "@Weekday") {
		t.Fatalf("expected @Weekday inserted into pattern, got %q", cs.tplEditTitlePattern)
	}

	fx.app.closeCollectionTemplateEditor()
	tt.Frame()

	// 3. Record Layout popover shows visual thumbnails with concise "Right panel" and "Top inline" labels (no parentheticals!).
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	if err := tt.Click("Layout"); err != nil {
		t.Fatalf("click Layout in Side-Peek: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Right panel") || !tt.HasText("Top inline") {
		t.Fatalf("expected concise 'Right panel' and 'Top inline' visual layout options; texts=%v", tt.Texts())
	}
	if tt.HasText("Right panel (click to show)") || tt.HasText("Top inline (above content)") {
		t.Fatalf("legacy verbose layout parentheticals must be removed; texts=%v", tt.Texts())
	}
	if err := tt.Click("Top inline"); err != nil {
		t.Fatalf("click Top inline layout card: %v", err)
	}
	tt.Frame()
	updatedDB, _ := fx.st.FindDatabase(col.ID)
	if updatedDB.ParseSystemProps().EffectiveRecordLayout() != model.RecordLayoutTopInline {
		t.Fatalf("expected RecordLayoutTopInline saved")
	}
}

func TestIssue51UndoCoverageCollectionPropertyViewTemplateAndErrorToasts(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Undo Coverage DB",
		Template: "tasks",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbID := col.ID
	scoreProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Score",
		Type:       "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item One", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Item Two", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	v95, v42 := `95`, `42`
	_, _ = fx.ops.SetNotePropertyValue(ctx, r1.ID, scoreProp.ID, noteops.SetPropertyValueInput{ValueType: "number", ValueJSON: &v95})
	_, _ = fx.ops.SetNotePropertyValue(ctx, r2.ID, scoreProp.ID, noteops.SetPropertyValueInput{ValueType: "number", ValueJSON: &v42})

	boardV, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{
		DatabaseID: &dbID,
		Name:       "Sprint Board",
		ViewType:   "board",
		FilterJSON: json.RawMessage(`{"match":"and","rules":[{"id":"r1","prop":"__title__","op":"contains","value":"Item"}]}`),
		SortJSON:   json.RawMessage(`[{"prop":"__title__","dir":"desc"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}

	tplBody := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Reusable body text"}]}]}`)
	tpl, err := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Daily Standup",
		TitlePattern: "Standup — {{date}}",
		ContentJSON:  tplBody,
		IsDefault:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1400, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	clearToasts := func() {
		for fx.app.dismissFrontToast() {
		}
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
	}

	// 1. Delete Property ("Score") -> ToastUndo restores BOTH property schema AND cell values (95, 42)!
	if err := tt.Click("Column options: Score"); err != nil {
		t.Fatalf("open Column options Score: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Edit property…"); err != nil {
		t.Fatalf("open Edit property Score: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete on Score property: %v", err)
	}
	tt.Frame()
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), col.ID) {
		if p.ID == scoreProp.ID {
			t.Fatalf("expected Score property deleted before Undo")
		}
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after deleting Score property: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	restoredPropFound := false
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), col.ID) {
		if p.Name == "Score" && p.Type == "number" {
			restoredPropFound = true
		}
	}
	if !restoredPropFound {
		t.Fatalf("expected Score property restored after Undo")
	}
	valsAfterUndo := buildPropValueMap(fx.st.Snapshot())
	if g1, _ := decodeCellRawValue("number", valsAfterUndo[r1.ID][scoreProp.ID].ValueJSON); g1 != "95" {
		t.Fatalf("expected r1 Score cell value '95' restored after Undo, got %q", g1)
	}
	if g2, _ := decodeCellRawValue("number", valsAfterUndo[r2.ID][scoreProp.ID].ValueJSON); g2 != "42" {
		t.Fatalf("expected r2 Score cell value '42' restored after Undo, got %q", g2)
	}
	clearToasts()

	// 2. Delete View ("Sprint Board") -> ToastUndo restores exact view with FilterJSON & SortJSON!
	if err := tt.Click("Sprint Board"); err != nil {
		t.Fatalf("switch to Sprint Board view: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Sprint Board"); err != nil {
		t.Fatalf("open View Options on Sprint Board: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete view"); err != nil {
		t.Fatalf("click Delete view: %v", err)
	}
	tt.Frame()
	if len(collectionViewsForDB(fx.st.Snapshot(), col.ID)) != 1 {
		t.Fatalf("expected 1 view left after deleting Sprint Board")
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after deleting Sprint Board view: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	var restoredView *model.View
	for _, v := range collectionViewsForDB(fx.st.Snapshot(), col.ID) {
		if v.ID == boardV.ID || v.Name == "Sprint Board" {
			cp := v
			restoredView = &cp
			break
		}
	}
	if restoredView == nil || restoredView.ViewType != "board" || !strings.Contains(restoredView.FilterJSON, "Item") || !strings.Contains(restoredView.SortJSON, "desc") {
		t.Fatalf("expected Sprint Board view restored with exact config, got %+v", restoredView)
	}
	clearToasts()

	// 3. Delete Template ("Daily Standup") -> ToastUndo restores template with TitlePattern, Body, and IsDefault!
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open templates popover: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Actions for Daily Standup"); err != nil {
		t.Fatalf("open actions for Daily Standup: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete on Daily Standup template: %v", err)
	}
	tt.Frame()
	if len(collectionTemplatesForDB(fx.st.Snapshot(), col.ID)) != 0 {
		t.Fatalf("expected 0 templates after deleting Daily Standup")
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after deleting template: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	restoredTpls := collectionTemplatesForDB(fx.st.Snapshot(), col.ID)
	if len(restoredTpls) != 1 || restoredTpls[0].Name != "Daily Standup" || restoredTpls[0].TitlePattern != "Standup — {{date}}" || !restoredTpls[0].IsDefault {
		t.Fatalf("expected Daily Standup template fully restored after Undo, got %+v", restoredTpls)
	}
	if detail, err := fx.ops.GetCollectionTemplate(ctx, col.ID, tpl.ID); err != nil || !strings.Contains(detail.Markdown, "Reusable body text") {
		t.Fatalf("expected template body restored after Undo, err=%v detail=%+v", err, detail)
	}
	fx.app.closeCollectionPopovers()
	clearToasts()

	// 4. Delete Collection -> ToastUndo restores Collection cleanly via RestoreDatabase!
	fx.app.DeleteCollection(col.ID)
	tt.Frame()
	tt.Frame()
	if _, ok := fx.st.FindDatabase(col.ID); ok {
		t.Fatalf("expected Collection moved to Trash before Undo")
	}
	if !tt.HasText("Collection moved to Trash") {
		t.Fatalf("expected 'Collection moved to Trash' toast; texts=%v", tt.Texts())
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after DeleteCollection: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if _, ok := fx.st.FindDatabase(col.ID); !ok {
		t.Fatalf("expected Collection restored from Trash after Undo; texts=%v", tt.Texts())
	}
	clearToasts()

	// 5. Honest Error Surfacing on Side-Peek & Template save failures (instead of silent swallow!).
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	fx.app.openCollectionSidePeek(r1.ID, false)
	tt.Frame()
	// Hard-delete record behind the scenes so flushPeekNote encounters a genuine persistence error.
	_, _ = fx.ops.DeleteNote(ctx, r1.ID, true)
	fx.app.colState().peekTitle = "Unsaved edit after hard delete"
	fx.app.colState().peekDirty = true
	fx.app.flushPeekNote()
	tt.Frame()
	if !tt.HasText("Failed to save record") {
		t.Fatalf("expected ToastError 'Failed to save record' when Side-Peek persistence fails; texts=%v", tt.Texts())
	}
	fx.app.colState().peekNoteID = ""
	fx.app.colState().peekLoadedID = ""
	fx.app.dismissFrontToast()
	tt.Frame()

	fx.app.openCollectionTemplateEditor(col.ID, tpl.ID, false)
	tt.Frame()
	_, _ = fx.ops.DeleteCollectionTemplate(ctx, col.ID, tpl.ID, true)
	fx.app.colState().tplEditName = "Unsaved template edit"
	fx.app.colState().tplEditDirty = true
	fx.app.flushTemplateEditor()
	tt.Frame()
	if !tt.HasText("Failed to save template") {
		t.Fatalf("expected ToastError 'Failed to save template' when Template Side-Peek persistence fails; texts=%v", tt.Texts())
	}
}

func TestIssue51EmbeddedInPlaceSidePeekSwitcherZeroJitterHeaderSortTabStepAndGalleryNew(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	colA, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Alpha Tasks",
		Template: "blank",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbA := colA.ID
	ownerProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbA,
		Name:       "Owner",
		Type:       "text",
	})
	if err != nil {
		t.Fatal(err)
	}
	stageProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbA,
		Name:       "Stage",
		Type:       "select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"s_plan","label":"Planned","color":"blue"},{"id":"s_live","label":"Live","color":"green"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &dbA, Name: "Gallery", ViewType: "gallery"})
	_, _ = fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &dbA, Name: "Board", ViewType: "board"})
	nCharlie, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Charlie Item", DatabaseID: &dbA})
	nAlpha, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha Item", DatabaseID: &dbA})
	_ = nCharlie
	_ = nAlpha

	// Second Collection (empty, with Gallery view) to test Embedded Switcher + Empty Embedded Gallery CTA!
	colB, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Beta Gallery",
		Template: "blank",
	})
	if err != nil {
		t.Fatal(err)
	}
	dbB := colB.ID
	_, _ = fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &dbB, Name: "Gallery", ViewType: "gallery"})

	// Create host Note embedding colA.
	embedDoc := &editor.DocumentAST{
		Blocks: []*editor.BlockNode{
			editor.NewParagraphBlock("Host note narrative."),
			editor.NewCollectionBlock(colA.ID, colA.Name),
		},
	}
	hostNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Project Hub",
		ContentJSON: editor.EncodeDocument(embedDoc),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1360, 880, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// --- 1. Embedded Collection opens Record Side-Peek IN PLACE (stays on RouteNote) + Collection Switcher + Empty Gallery CTA ---
	fx.app.OpenNote(hostNote.ID)
	tt.Frame()
	tt.Frame()

	// Click "+ New embedded record" -> opens Record Side-Peek in place over Project Hub (stays on RouteNote)!
	if err := tt.Click("New embedded record"); err != nil {
		t.Fatalf("click New embedded record: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != hostNote.ID {
		t.Fatalf("expected in-place Side-Peek on RouteNote(%s), got route=%v id=%q", hostNote.ID, fx.app.CurrentRoute(), fx.app.CurrentTarget().ID)
	}
	if fx.app.colState().peekNoteID == "" {
		t.Fatalf("expected Record Side-Peek drawer open in place over RouteNote")
	}
	if !tt.HasText("Open in full page") {
		t.Fatalf("expected rendered Side-Peek drawer over RouteNote; texts=%v", tt.Texts())
	}
	// Close Side-Peek -> still on Project Hub!
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close in-place Side-Peek: %v", err)
	}
	tt.Frame()
	if fx.app.colState().peekNoteID != "" || fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected Side-Peek closed while remaining on RouteNote")
	}

	// Switch embedded Collection from Alpha Tasks -> Beta Gallery in 1 click via Collection Switcher pill!
	if err := tt.Click("Switch collection: Alpha Tasks"); err != nil {
		t.Fatalf("click embedded Collection switcher: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Choose collection: Beta Gallery"); err != nil {
		t.Fatalf("choose Beta Gallery in switcher: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Beta Gallery") {
		t.Fatalf("expected embedded block switched to 'Beta Gallery'; texts=%v", tt.Texts())
	}
	// Verify switched databaseId persisted in Note JSON!
	reloadedHost, err := fx.ops.GetNote(ctx, hostNote.ID)
	if err != nil || !strings.Contains(string(reloadedHost.ContentJSON), colB.ID) {
		t.Fatalf("expected switched embedded databaseId %s persisted in host note JSON, got %s", colB.ID, string(reloadedHost.ContentJSON))
	}

	// Switch embedded Beta Gallery to Gallery view (empty) -> verify "+ New record" CTA exists and opens Side-Peek in place!
	if err := tt.Click("Embedded view: Gallery"); err != nil {
		t.Fatalf("click Embedded view: Gallery: %v", err)
	}
	tt.Frame()
	if !tt.HasText("No records yet") || !tt.HasText("New record") {
		t.Fatalf("expected empty Embedded Gallery CTA ('No records yet' + 'New record'); texts=%v", tt.Texts())
	}
	if err := tt.Click("New record"); err != nil {
		t.Fatalf("click empty Embedded Gallery New record CTA: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.colState().peekNoteID == "" {
		t.Fatalf("expected empty Embedded Gallery CTA to create record & open Side-Peek in place on RouteNote")
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// --- 2. Full Collection View: Zero Tab Hover Jitter (0.0pt), Header Sort, Tab/Shift+Tab Cell Stepping, Inline Option Rename & Swatch Picker, Gallery + New ---
	fx.app.OpenCollection(colA.ID)
	tt.Move(8, 8)
	tt.Frame()
	tt.Frame()

	// 2a. Zero Tab Hover Jitter: hovering active "Table" tab must produce 0.0pt shift on sibling "Gallery" tab & "+" button!
	tabTableRest, ok1 := tt.Find("Table")
	tabGalRest, ok2 := tt.Find("Gallery")
	addViewRest, ok3 := tt.Find("Add view")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing view tabs at rest: table=%v gallery=%v add=%v", ok1, ok2, ok3)
	}
	tt.Move(tabTableRest.X+tabTableRest.W/2, tabTableRest.Y+tabTableRest.H/2)
	tt.Frame()
	tt.Frame()
	tabTableHover, _ := tt.Find("Table")
	tabGalHover, _ := tt.Find("Gallery")
	addViewHover, _ := tt.Find("Add view")
	if math.Abs(float64(tabTableHover.W-tabTableRest.W)) > 0.01 ||
		math.Abs(float64(tabGalHover.X-tabGalRest.X)) > 0.01 ||
		math.Abs(float64(addViewHover.X-addViewRest.X)) > 0.01 {
		t.Fatalf("active View Tab hover caused horizontal jitter! tableW %.2f->%.2f, galleryX %.2f->%.2f, addX %.2f->%.2f",
			tabTableRest.W, tabTableHover.W, tabGalRest.X, tabGalHover.X, addViewRest.X, addViewHover.X)
	}
	tt.Move(8, 8)
	tt.Frame()

	// 2b. Clickable "Name" & "Last edited" Table headers toggle ascending / descending sort!
	if err := tt.Click("Name"); err != nil {
		t.Fatalf("click Name table header to sort ASC: %v", err)
	}
	tt.Frame()
	rAlpha, okA := tt.Find("Alpha Item")
	rCharlie, okC := tt.Find("Charlie Item")
	if !okA || !okC || !(rAlpha.Y < rCharlie.Y) {
		t.Fatalf("expected Name ASC sort (Alpha < Charlie), got alphaY=%.1f charlieY=%.1f", rAlpha.Y, rCharlie.Y)
	}
	if err := tt.Click("Name"); err != nil {
		t.Fatalf("click Name table header again to sort DESC: %v", err)
	}
	tt.Frame()
	rAlpha, _ = tt.Find("Alpha Item")
	rCharlie, _ = tt.Find("Charlie Item")
	if !(rCharlie.Y < rAlpha.Y) {
		t.Fatalf("expected Name DESC sort (Charlie < Alpha), got charlieY=%.1f alphaY=%.1f", rCharlie.Y, rAlpha.Y)
	}
	if err := tt.Click("Last edited"); err != nil {
		t.Fatalf("click Last edited header to sort: %v", err)
	}
	tt.Frame()
	curViews := collectionViewsForDB(fx.st.Snapshot(), colA.ID)
	sorts := parseViewSortRules(curViews[0].SortJSON)
	if len(sorts) == 0 || sorts[0].PropID != viewSysPropEdited || sorts[0].Dir != "desc" {
		t.Fatalf("expected Last edited header click to sort by __edited__ desc, got %+v", sorts)
	}
	if err := tt.Click("Last edited"); err != nil {
		t.Fatalf("click Last edited header again to flip asc: %v", err)
	}
	tt.Frame()
	sorts = parseViewSortRules(collectionViewsForDB(fx.st.Snapshot(), colA.ID)[0].SortJSON)
	if len(sorts) == 0 || sorts[0].PropID != viewSysPropEdited || sorts[0].Dir != "asc" {
		t.Fatalf("expected second Last edited header click to flip to asc, got %+v", sorts)
	}

	// 2c. Tab / Shift+Tab cell navigation across a Collection Table row!
	if err := tt.Click("Alpha Item"); err != nil {
		t.Fatalf("click Alpha Item title cell to enter inline edit: %v", err)
	}
	tt.Frame()
	cs := fx.app.colState()
	if cs.editingRowID != nAlpha.ID || cs.editingPropID != "__title__" {
		t.Fatalf("expected inline editing Title cell on nAlpha, got row=%q prop=%q", cs.editingRowID, cs.editingPropID)
	}
	// Press Tab -> steps to Owner (text cell)!
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cs.editingRowID != nAlpha.ID || cs.editingPropID != ownerProp.ID {
		t.Fatalf("expected Tab from Title to step into Owner cell (%s), got row=%q prop=%q", ownerProp.ID, cs.editingRowID, cs.editingPropID)
	}
	tt.Type("Shaw")
	tt.Frame()
	// Press Tab -> saves "Shaw" and steps into Stage (select cell popover)!
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cs.selectCellRow != nAlpha.ID || cs.selectCellProp != stageProp.ID {
		t.Fatalf("expected Tab from Owner to open Stage Select popover (%s), got row=%q prop=%q", stageProp.ID, cs.selectCellRow, cs.selectCellProp)
	}
	if gotOwner, _ := decodeCellRawValue("text", buildPropValueMap(fx.st.Snapshot())[nAlpha.ID][ownerProp.ID].ValueJSON); gotOwner != "Shaw" {
		t.Fatalf("expected Tab to persist 'Shaw' before stepping, got %q", gotOwner)
	}
	// Press Shift+Tab -> steps backward from Stage Select popover back to Owner cell!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if cs.editingRowID != nAlpha.ID || cs.editingPropID != ownerProp.ID {
		t.Fatalf("expected Shift+Tab to step back to Owner cell (%s), got row=%q prop=%q", ownerProp.ID, cs.editingRowID, cs.editingPropID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2d. Select Option inline rename + Color Swatch Palette Popover + Consistent Outside-Click Commit & Esc Cancel!
	if err := tt.Click("Column options: Stage"); err != nil {
		t.Fatalf("open Column options Stage: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Edit property…"); err != nil {
		t.Fatalf("open Edit property Stage: %v", err)
	}
	tt.Frame()
	// Click option pill to rename inline!
	if err := tt.Click("Rename option: Planned"); err != nil {
		t.Fatalf("click Rename option: Planned: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	cs.propOptEditText = "Scoped"
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cs.propEditorOpts[0].Label != "Scoped" {
		t.Fatalf("expected inline option rename to 'Scoped', got %q", cs.propEditorOpts[0].Label)
	}
	// Click color dot -> opens Semantic Color Swatch Palette Popover -> click "Color: rose" directly!
	if err := tt.Click("Change color: Scoped"); err != nil {
		t.Fatalf("click color dot for Scoped: %v", err)
	}
	tt.Frame()
	if cs.propColorPickerOptID == "" {
		t.Fatalf("expected semantic color swatch popover opened")
	}
	if err := tt.Click("Color: rose"); err != nil {
		t.Fatalf("click rose swatch directly: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !cs.propEditorOpen {
		t.Fatalf("clicking color swatch must keep parent Property Editor popover open")
	}
	if cs.propEditorOpts[0].Color != "rose" {
		t.Fatalf("expected option color directly set to 'rose', got %q", cs.propEditorOpts[0].Color)
	}
	// Click outside col-prop-editor-popover -> commits/applies changes cleanly (consistent with col-view-menu-popover)!
	cs.propEditorName = "Lifecycle"
	tt.Frame()
	tt.ClickAt(1200, 760)
	tt.Frame()
	if cs.propEditorOpen {
		t.Fatalf("expected outside click to close Property Editor")
	}
	var updatedStage *model.PropertyDefinition
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), colA.ID) {
		if p.ID == stageProp.ID {
			cp := p
			updatedStage = &cp
		}
	}
	if updatedStage == nil || updatedStage.Name != "Lifecycle" {
		t.Fatalf("expected outside click to commit renamed property 'Lifecycle', got %+v", updatedStage)
	}
	optsAfter := parsePropertyOptionsOrdered(updatedStage.ConfigJSON)
	if len(optsAfter) < 1 || optsAfter[0].Label != "Scoped" || optsAfter[0].Color != "rose" {
		t.Fatalf("expected inline renamed & recolored option persisted, got %+v", optsAfter)
	}

	// Re-open Property Editor, edit name, press Esc -> cancels/reverts without saving!
	if err := tt.Click("Column options: Lifecycle"); err != nil {
		t.Fatalf("re-open Column options Lifecycle: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Edit property…"); err != nil {
		t.Fatalf("re-open Edit property Lifecycle: %v", err)
	}
	tt.Frame()
	cs.propEditorName = "ShouldBeReverted"
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cs.propEditorOpen {
		t.Fatalf("expected Esc to close Property Editor")
	}
	for _, p := range collectionPropsForDB(fx.st.Snapshot(), colA.ID) {
		if p.ID == stageProp.ID && p.Name != "Lifecycle" {
			t.Fatalf("expected Esc to revert unsaved property rename, got %q", p.Name)
		}
	}

	// 2e. Gallery "+ New" card in full Collection Gallery view!
	if err := tt.Click("Gallery"); err != nil {
		t.Fatalf("switch to Gallery tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("New gallery record"); err != nil {
		t.Fatalf("click Gallery '+ New' card: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if fx.app.colState().peekNoteID == "" {
		t.Fatalf("expected Gallery '+ New' card to create record & open Side-Peek")
	}
}

func TestIssue51RetinaVisualAudit(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE51_VERIFY_DIR"))
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	if _, err := fx.ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	colID := noteops.DemoCollectionRoadmapID
	props := collectionPropsForDB(fx.st.Snapshot(), colID)
	rows := collectionRowsForDB(fx.st.Snapshot(), colID)
	var dateProp, statusProp model.PropertyDefinition
	for _, p := range props {
		if p.Type == "date" && dateProp.ID == "" {
			dateProp = p
		}
		if (p.Type == "status" || p.Type == "select") && statusProp.ID == "" {
			statusProp = p
		}
	}
	if dateProp.ID == "" {
		dbCopy := colID
		dp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
			DatabaseID: &dbCopy,
			Name:       "Target Date",
			Type:       "date",
		})
		if err != nil {
			t.Fatal(err)
		}
		dateProp = *dp
		_ = fx.st.Refresh(ctx)
	}
	if len(rows) > 0 {
		fx.app.saveCollectionCellValue(rows[0].ID, dateProp, "2026-11-18", false)
	}

	// Seed a second Collection + a compact hub note with an embedded Collection right near the top
	// so scene 3 visibly showcases the embedded Collection + Switcher chevron alongside the in-place Side-Peek!
	if _, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Release Checklist",
		Template: "tasks",
	}); err != nil {
		t.Fatal(err)
	}
	embedHubDoc := &editor.DocumentAST{
		Blocks: []*editor.BlockNode{
			editor.NewParagraphBlock("Live sprint roadmap embedded right inside this note — clicking any record opens Side-Peek in place."),
			editor.NewCollectionBlock(colID, "Product Roadmap"),
		},
	}
	embedHubNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Q4 Launch Plan",
		ContentJSON: editor.EncodeDocument(embedHubDoc),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)

	const winW, winH = 1280, 840
	renderPass := func(dark bool, suffix string) {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()

		// 1. Visual Calendar Date Picker open on a Collection Date cell
		fx.app.OpenCollection(colID)
		tt.Move(4, 4)
		tt.Frame()
		tt.Frame()
		if len(rows) > 0 {
			if err := tt.Click("Edit " + dateProp.Name + " " + rows[0].ID); err != nil {
				t.Fatalf("[%s] open Date Picker on cell: %v", suffix, err)
			}
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()
			saveRetinaPNG(t, outDir, "01_date_picker_"+suffix+".png", tt.Image())
			fx.app.closeCollectionPopovers()
			tt.Frame()
		}

		// 2. Template Side-Peek Editor showing clickable variable chips + live resolved title preview
		tpls := collectionTemplatesForDB(fx.st.Snapshot(), colID)
		if len(tpls) > 0 {
			fx.app.openCollectionTemplateEditor(colID, tpls[0].ID, false)
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()
			saveRetinaPNG(t, outDir, "02_template_chips_preview_"+suffix+".png", tt.Image())
			fx.app.closeCollectionTemplateEditor()
			tt.Frame()
		}

		// 3. Embedded Collection inside a Note with Record Side-Peek open in-place
		fx.app.OpenNote(embedHubNote.ID)
		tt.Move(4, 4)
		tt.Frame()
		tt.Frame()
		if len(rows) > 0 {
			fx.app.openCollectionSidePeek(rows[0].ID, false)
			tt.Frame()
			tt.Frame()
			saveRetinaPNG(t, outDir, "03_embedded_sidepeek_"+suffix+".png", tt.Image())
			fx.app.closeCollectionDialogsOrPeek()
			tt.Frame()
		}

		// 4. Record Layout visual thumbnail menu
		fx.app.OpenCollection(colID)
		tt.Move(4, 4)
		tt.Frame()
		if len(rows) > 0 {
			fx.app.openCollectionSidePeek(rows[0].ID, false)
			tt.Frame()
			if err := tt.Click("Layout"); err != nil {
				t.Fatalf("[%s] click Layout: %v", suffix, err)
			}
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()
			saveRetinaPNG(t, outDir, "04_layout_thumbnails_"+suffix+".png", tt.Image())
			fx.app.closeCollectionPopovers()
			fx.app.closeCollectionDialogsOrPeek()
			tt.Frame()
		}

		// 5. Select option inline rename + semantic color swatch palette popover
		if statusProp.ID != "" {
			if err := tt.Click("Column options: " + statusProp.Name); err != nil {
				t.Fatalf("[%s] open Column options %s: %v", suffix, statusProp.Name, err)
			}
			tt.Frame()
			if err := tt.Click("Edit property…"); err != nil {
				t.Fatalf("[%s] open Edit property %s: %v", suffix, statusProp.Name, err)
			}
			tt.Frame()
			opts := parsePropertyOptionsOrdered(statusProp.ConfigJSON)
			if len(opts) > 0 {
				if err := tt.Click("Change color: " + opts[0].Label); err != nil {
					t.Fatalf("[%s] open color swatch popover: %v", suffix, err)
				}
				tt.Move(4, 4)
				tt.Frame()
				tt.Frame()
				saveRetinaPNG(t, outDir, "05_color_swatch_"+suffix+".png", tt.Image())
			}
			fx.app.closeCollectionPopovers()
			tt.Frame()
		}
	}

	renderPass(false, "light")
	renderPass(true, "dark")
}

func TestTrackDCollectionsAndTemplatesUXPolish(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Track D Board"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	statusProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Stage",
		Type:       "status",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"s_cn","label":"已完成","color":"green","group":"in_progress"}]}`),
	})
	if err != nil {
		t.Fatalf("CreateProperty status: %v", err)
	}
	numProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       "Points",
		Type:       "number",
	})
	if err != nil {
		t.Fatalf("CreateProperty number: %v", err)
	}
	_ = numProp
	if propTypeIcon("number") != "sigma" {
		t.Fatalf("expected Number property icon 'sigma', got %q", propTypeIcon("number"))
	}
	if got := formatDisplayDate("2026-12-08"); got != "Dec 8, 2026" {
		t.Fatalf("expected formatDisplayDate('2026-12-08') == 'Dec 8, 2026', got %q", got)
	}

	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "First Item", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Second Item", DatabaseID: &dbID})
	if err != nil {
		t.Fatal(err)
	}
	_ = r2
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Embedded single-view collection omits 2nd tab strip, hides dead-end batch checkboxes, and uses honest shared-view tooltips.
	ttEmb := ui.NewTesterWith(func(c *ui.Context) {
		fx.app.renderEmbeddedCollectionBlock(c, "blk-trackd", dbID, false, false)
	}, 960, 620, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttEmb.Frame()
	if _, ok := ttEmb.Access("Embedded view: Table"); ok {
		t.Fatal("expected single-view embedded collection to omit redundant 2nd view-tabs strip")
	}
	for _, node := range ttEmb.AccessAll() {
		if node.Role == ui.RoleCheckBox {
			t.Fatalf("embedded Table must not render dead-end batch selection checkbox: %+v", node)
		}
		if node.Name == "Filter embedded view" && !strings.Contains(node.Description, "shared view") {
			t.Fatalf("expected honest shared-view tooltip on Filter embedded view, got %q", node.Description)
		}
		if node.Name == "Add embedded view" && node.Description != "Add view to collection" {
			t.Fatalf("expected tooltip 'Add view to collection', got %q", node.Description)
		}
	}

	// 2. Full-page: blank incomplete filter rule is NOT counted in Filter (N) or rendered as a blue chip!
	views := collectionViewsForDB(fx.st.Snapshot(), dbID)
	blankRuleJSON := json.RawMessage(`{"match":"and","rules":[{"id":"r_blank","prop":"__title__","op":"contains","value":""}]}`)
	if _, err := fx.ops.UpdateView(ctx, views[0].ID, noteops.UpdateViewInput{FilterJSON: &blankRuleJSON}); err != nil {
		t.Fatal(err)
	}
	boardV, err := fx.ops.CreateView(ctx, noteops.CreateViewInput{DatabaseID: &dbID, Name: "Board", ViewType: "board"})
	if err != nil {
		t.Fatal(err)
	}
	_ = boardV
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(dbID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if tt.HasText("Filter (1)") || tt.HasText("Name contains …") {
		t.Fatalf("blank incomplete filter rule must not count as active or render fake chip; texts=%v", tt.Texts())
	}

	// 3. Board view: dynamic "No stage" label, hides unsupported "Created" toggle in Properties popover, and exposes hover Edit property!
	if err := tt.Click("Board"); err != nil {
		t.Fatalf("switch to Board: %v", err)
	}
	tt.Frame()
	if !tt.HasText("No stage") {
		t.Fatalf("expected dynamic 'No stage' column header on Board grouped by Stage; texts=%v", tt.Texts())
	}
	if _, dup := tt.Access("New in No stage"); dup {
		t.Fatal("expected redundant Board column header '+' button removed")
	}
	if err := tt.Click("Properties"); err != nil {
		t.Fatalf("open Properties popover: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Access("Toggle in view: Created"); ok {
		t.Fatal("expected no-op 'Created' toggle hidden in Board Properties popover")
	}
	if err := tt.Click("Edit property: Stage"); err != nil {
		t.Fatalf("edit property directly from Properties popover: %v", err)
	}
	tt.Frame()
	// Collapsed type selector on edit + Status group cycling for non-English option "已完成"!
	if _, ok := tt.Access("Property type: Status"); !ok {
		t.Fatalf("expected compact collapsed 'Property type: Status' toggle when editing property")
	}
	if err := tt.Click("Status group for 已完成: In progress"); err != nil {
		t.Fatalf("cycle status group for 已完成: %v", err)
	}
	tt.Frame()
	if got := fx.app.colState().propEditorOpts[0].Group; got != model.StatusGroupComplete {
		t.Fatalf("expected 已完成 group cycled to complete, got %q", got)
	}
	// Changing from Status to Text shows inline amber data-loss warning!
	if err := tt.Click("Property type: Status"); err != nil {
		t.Fatalf("expand type selector: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Type: Text"); err != nil {
		t.Fatalf("choose Type: Text: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Changing type removes existing options.") {
		t.Fatalf("expected inline amber warning when changing away from option-based type; texts=%v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel property editor: %v", err)
	}
	_ = statusProp

	// 4. Switching Record layout to "Right panel" keeps rightDetailsOpen = true!
	fx.app.openCollectionSidePeek(r1.ID, false)
	fx.app.colState().rightDetailsOpen = false
	fx.app.setCollectionRecordLayout(*col, model.RecordLayoutRightDetails)
	if !fx.app.colState().rightDetailsOpen {
		t.Fatal("expected switching Record layout to 'Right panel' to open rightDetailsOpen so properties stay visible")
	}
	tt.Frame()
	if _, ok := tt.Access("Next record"); !ok {
		t.Fatal("expected 'Next record' stepping button in Side-Peek header when multiple records exist")
	}

	// 5. Template editor: load error banner + Retry on missing template; caret-aware variable chip insertion!
	fx.app.openCollectionTemplateEditor(dbID, "missing-tpl-id", false)
	tt.Frame()
	if !tt.HasText("Unable to load template") || !tt.HasText("Retry") {
		t.Fatalf("expected inline load error banner + Retry for missing template; texts=%v", tt.Texts())
	}
	fx.app.closeCollectionTemplateEditor()

	tpl, err := fx.ops.CreateCollectionTemplate(ctx, dbID, noteops.CreateCollectionTemplateInput{
		Name:         "Sprint Brief",
		TitlePattern: "Alpha Beta",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.openCollectionTemplateEditor(dbID, tpl.ID, false)
	fx.app.colState().tplPatCaretRune = 5 // right after "Alpha"
	tt.Frame()
	if err := tt.Click("@Today"); err != nil {
		t.Fatalf("click @Today variable chip: %v", err)
	}
	tt.Frame()
	if got := fx.app.colState().tplEditTitlePattern; got != "Alpha @Today Beta" {
		t.Fatalf("expected @Today inserted at caret 5 -> 'Alpha @Today Beta', got %q", got)
	}
}
