package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestGlobalUXStage1PinnedSyncReloadConflictHistoryToastAndPendingLabel(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. Honest sync status label when PendingOps > 0
	now := time.Now()
	stPending1 := syncfolder.SyncStatus{
		Enabled:      true,
		State:        syncfolder.StateIdle,
		LastSyncedAt: now.UnixMilli(),
		PendingOps:   1,
	}
	if got := formatSyncStatusLabel(stPending1, now); got != "Pending sync · 1 change" {
		t.Fatalf("expected 'Pending sync · 1 change', got %q", got)
	}
	stPending3 := stPending1
	stPending3.PendingOps = 3
	if got := formatSyncStatusLabel(stPending3, now); got != "Pending sync · 3 changes" {
		t.Fatalf("expected 'Pending sync · 3 changes', got %q", got)
	}

	// 2. Sync conflict event ID parsing + Toast "History" opens exact conflicted note even from Home!
	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Conflict Note A", Content: "Original A"})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	updA := "Updated A"
	if _, err := fx.ops.UpdateNote(ctx, noteA.ID, noteops.UpdateNoteInput{Content: &updA}); err != nil {
		t.Fatalf("UpdateNote A: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenHome()
	fx.app.onWorkspaceChangeEvent(model.ChangeEvent{
		Entity: "workspace",
		ID:     "sync:conflict:1:" + noteA.ID,
		Action: "sync",
	})
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if err := tt.Click("History"); err != nil {
		t.Fatalf("expected History action on sync conflict toast from Home: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !fx.app.historyOpen || fx.app.historyNoteID != noteA.ID {
		t.Fatalf("expected Version History opened for exact conflicted note %s, got open=%v id=%q", noteA.ID, fx.app.historyOpen, fx.app.historyNoteID)
	}

	// 3. Pinned Note hot-reloads on workspace/sync event instead of keeping stale memory!
	pinSess := fx.app.NewPinnedNoteSession(noteA.ID, PinnedNoteHooks{})
	defer pinSess.Close()
	pt := ui.NewTesterWith(pinSess.View, 520, 440, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	pt.Frame()

	remoteTitle := "Synced Remote Title"
	remoteContent := "Fresh synced paragraph from another device"
	if _, err := fx.ops.UpdateNote(ctx, noteA.ID, noteops.UpdateNoteInput{
		Title:   &remoteTitle,
		Content: &remoteContent,
	}); err != nil {
		t.Fatalf("remote UpdateNote: %v", err)
	}
	pinSess.onWorkspaceChangeEvent(model.ChangeEvent{
		Entity: "workspace",
		ID:     "sync",
		Action: "sync",
	})
	pinSess.waitForChangeWorker()
	pt.Frame()
	pt.Frame()
	if pinSess.title != remoteTitle {
		t.Fatalf("expected idle Pinned Note to hot-reload synced title %q, got %q", remoteTitle, pinSess.title)
	}

	// 4. Direct image picker wired on Quick Note, Pinned Note, and External .md windows!
	pickedCount := 0
	fx.app.SetPickImageFunc(func(onPicked func(*contracts.UploadedBlob, error)) {
		pickedCount++
		onPicked(&contracts.UploadedBlob{SHA256: "abc123def456", MimeType: "image/png", SizeBytes: 42}, nil)
	})
	qnEd := fx.app.ensureQuickNoteEditor()
	if qnEd == nil {
		t.Fatalf("expected Quick Note editor initialized")
	}
	extPath := filepath.Join(t.TempDir(), "sample.md")
	_ = os.WriteFile(extPath, []byte("# Hello\n\nBody text\n"), 0o644)
	extSess := fx.app.NewExternalMDSession(extPath, ExternalMDHooks{})
	defer extSess.Close()

	// Verify ExternalMDSession direct picker callback invokes custom hook cleanly
	var pickedBlob *contracts.UploadedBlob
	extSess.pickImageFileForExternal(func(u *contracts.UploadedBlob, err error) {
		if err != nil {
			t.Fatalf("external pick error: %v", err)
		}
		pickedBlob = u
	})
	if pickedCount != 1 || pickedBlob == nil || pickedBlob.SHA256 != "abc123def456" {
		t.Fatalf("expected ExternalMDSession image picker hook to fire, count=%d blob=%+v", pickedCount, pickedBlob)
	}
}

func TestGlobalUXStage2HomeVirtualizationAndCollectionHomeRename(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create 150 notes (exceeding old 128 preview cap + virtualization thresholds 48/60)
	for i := 0; i < 150; i++ {
		if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   fmt.Sprintf("Scale Note %03d", i),
			Content: fmt.Sprintf("Body excerpt for note %03d", i),
		}); err != nil {
			t.Fatalf("CreateNote %d: %v", i, err)
		}
	}
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Roadmap"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	// Collapse sidebar while measuring Home Grid/List virtualization so tt.Texts() counts only
	// Home viewport cards/rows rather than sidebar tree items.
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = true })
	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Verify Grid virtualization mounted only a bounded visible slice (far fewer than 150 note cards!)
	mountedNotes := 0
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "Scale Note ") {
			mountedNotes++
		}
	}
	if mountedNotes == 0 || mountedNotes >= 100 {
		t.Fatalf("expected virtualized Home Grid to mount a bounded visible slice (1..99), got %d", mountedNotes)
	}

	// Switch to Home List view -> verify bounded row virtualization as well
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.HomeViewMode = state.HomeViewList })
	tt.Frame()
	tt.Frame()
	mountedListNotes := 0
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "Scale Note ") {
			mountedListNotes++
		}
	}
	if mountedListNotes == 0 || mountedListNotes >= 100 {
		t.Fatalf("expected virtualized Home List to mount a bounded visible slice (1..99), got %d", mountedListNotes)
	}

	// Switch back to Grid with Sidebar OPEN -> opening Collection menu from Home -> Rename edits inline on Home card!
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = state.HomeViewGrid
		p.SidebarCollapsed = false
	})
	tt.Frame()
	fx.app.openSidebarRowMenuWithSource(rowMenuCollection, col.ID, col.Name, false, false, ui.Rect{X: 400, Y: 200, W: 28, H: 28}, true)
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("click Rename in Home Collection menu: %v", err)
	}
	tt.Frame()
	if !fx.app.inlineRenameFromHome || fx.app.inlineRenameKind != rowMenuCollection || fx.app.inlineRenameID != col.ID {
		t.Fatalf("expected Home Collection inline rename active on Home card, got fromHome=%v kind=%v id=%s", fx.app.inlineRenameFromHome, fx.app.inlineRenameKind, fx.app.inlineRenameID)
	}
}

func TestGlobalUXStage4EmbeddedControlsColumnHeaderMenuEscBatchDateAndTemplates(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Sprint Board"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dueProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "Due",
		Type:       "date",
	})
	if err != nil {
		t.Fatalf("CreateProperty Due: %v", err)
	}
	prioProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "Priority",
		Type:       "text",
	})
	if err != nil {
		t.Fatalf("CreateProperty Priority: %v", err)
	}
	r1, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha Task", DatabaseID: &col.ID})
	r2, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta Task", DatabaseID: &col.ID})
	_ = fx.st.Refresh(ctx)

	// 1. Column Header Menu: Sort ascending, Move right (ColumnOrder), and Hide in view!
	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if err := tt.Click("Column options: " + dueProp.Name); err != nil {
		t.Fatalf("click Column options Due: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Sort ascending") || !tt.HasText("Sort descending") || !tt.HasText("Move right") || !tt.HasText("Hide in view") {
		t.Fatalf("expected full Column Header Menu items, texts=%v", tt.Texts())
	}
	if err := tt.Click("Move right"); err != nil {
		t.Fatalf("click Move right: %v", err)
	}
	tt.Frame()
	views := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	if len(views) == 0 {
		t.Fatalf("expected collection view persisted after Move right")
	}
	orderedProps := orderCollectionPropsForView(views[0], collectionPropsForDB(fx.st.Snapshot(), col.ID))
	dueIdx, prioIdx := -1, -1
	for i, p := range orderedProps {
		if p.ID == dueProp.ID {
			dueIdx = i
		}
		if p.ID == prioProp.ID {
			prioIdx = i
		}
	}
	if dueIdx <= prioIdx {
		t.Fatalf("expected Due moved after Priority in ColumnOrder, got dueIdx=%d prioIdx=%d", dueIdx, prioIdx)
	}

	// 2. Batch Edit Date opens interactive Calendar (Today / Tomorrow / Clear) AND Esc clears row selection!
	cs := fx.app.colState()
	cs.selectedRows[r1.ID] = true
	cs.selectedRows[r2.ID] = true
	tt.Frame()
	if err := tt.Click("Edit property"); err != nil {
		t.Fatalf("click Edit property on batch bar: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Batch edit: Due"); err != nil {
		t.Fatalf("click Batch edit Due: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Today") || !tt.HasText("Tomorrow") || !tt.HasText("Su") || !tt.HasText("Sa") {
		t.Fatalf("expected interactive visual calendar picker in Batch Edit Date, texts=%v", tt.Texts())
	}
	if err := tt.Click("Today"); err != nil {
		t.Fatalf("click Today in Batch Edit Date: %v", err)
	}
	tt.Frame()
	todayISO := time.Now().Format("2006-01-02")
	valMap := buildPropValueMap(fx.st.Snapshot())
	gotD1, _ := decodeCellRawValue("date", valMap[r1.ID][dueProp.ID].ValueJSON)
	gotD2, _ := decodeCellRawValue("date", valMap[r2.ID][dueProp.ID].ValueJSON)
	if gotD1 != todayISO || gotD2 != todayISO {
		t.Fatalf("expected batch date applied to both rows (%s), got %q and %q", todayISO, gotD1, gotD2)
	}

	// Dismiss toast if open, then press Esc -> clears selectedRows!
	for fx.app.dismissFrontToast() {
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(cs.selectedRows) != 0 {
		t.Fatalf("expected Esc to clear Collection selectedRows, still had %d", len(cs.selectedRows))
	}

	// 3. Embedded Collection in Note shows Filter / Sort / Properties triggers + active filter chips!
	embedDoc := fmt.Sprintf(`{"type":"doc","content":[{"type":"moteCollection","attrs":{"databaseId":%q,"title":"Sprint Board"}}]}`, col.ID)
	hostNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Project Hub",
		ContentJSON: json.RawMessage(embedDoc),
	})
	if err != nil {
		t.Fatalf("CreateNote host: %v", err)
	}
	// Save a filter on the default view so active filter chips render immediately on the embed
	curViews := collectionViewsForDB(fx.st.Snapshot(), col.ID)
	fltJSON := json.RawMessage(`{"match":"and","rules":[{"id":"r1","prop":"__title__","op":"contains","value":"Alpha"}]}`)
	if _, err := fx.ops.UpdateView(ctx, curViews[0].ID, noteops.UpdateViewInput{FilterJSON: &fltJSON}); err != nil {
		t.Fatalf("UpdateView filter: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenNote(hostNote.ID)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Filter embedded view") || !tt.HasText("Sort embedded view") || !tt.HasText("Properties shown in embedded view") {
		t.Fatalf("expected Filter/Sort/Properties buttons on embedded collection header, texts=%v", tt.Texts())
	}
	if !tt.HasText("Name contains Alpha") {
		t.Fatalf("expected active filter summary chip on embedded collection, texts=%v", tt.Texts())
	}

	// 4. Caret-aware mid-string @ autocomplete inside Template Title pattern preserves trailing suffix!
	tpl, err := fx.ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		Name:         "Daily Standup",
		Scope:        "note",
		TitlePattern: "— Standup",
		Content:      "Today's focus: @Today",
	})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.openNoteTemplateEditor(tpl.ID, false)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Template title pattern"); err != nil {
		t.Fatalf("click Template title pattern: %v", err)
	}
	tt.Frame()
	// Move the real TextInputBase caret to rune 0 before "— Standup", then type "@To" + Enter!
	for range 12 {
		tt.Key(0, ui.KeyLeft)
	}
	tt.Frame()
	tt.Type("@To")
	tt.Frame()
	if !cs.tplPatMentionOpen {
		t.Fatalf("expected mid-string @To autocomplete popover open (pat=%q caret=%d)", cs.tplEditTitlePattern, cs.tplPatCaretRune)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cs.tplEditTitlePattern != "@Today— Standup" {
		t.Fatalf("expected mid-string @To + Enter to preserve suffix -> '@Today— Standup', got %q", cs.tplEditTitlePattern)
	}
}

func TestGlobalUXStage4MoveDialogUndoQuickNoteAndHistoryKeyboard(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	f1, _ := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"})
	f2, _ := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Marketing"})
	n, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Release Plan",
		Content:  "Version 1 content",
		FolderID: &f1.ID,
		Tags:     []string{"release", "roadmap"},
	})
	v2 := "Version 2 content"
	_, _ = fx.ops.UpdateNote(ctx, n.ID, noteops.UpdateNoteInput{Content: &v2})
	v3 := "Version 3 content"
	_, _ = fx.ops.UpdateNote(ctx, n.ID, noteops.UpdateNoteInput{Content: &v3})
	_ = fx.st.Refresh(ctx)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Move to… dialog search filter + Enter + ToastUndo restores original folder!
	fx.app.OpenMoveDialog(state.DocKindNote, n.ID)
	tt.Frame()
	tt.Type("Mark")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	gotNote, _ := fx.st.FindNote(n.ID)
	if gotNote.FolderID == nil || *gotNote.FolderID != f2.ID {
		t.Fatalf("expected Move dialog filter+Enter to move note to Marketing (%s), got %v", f2.ID, gotNote.FolderID)
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("expected Undo toast after MoveNoteToFolder: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	gotNote, _ = fx.st.FindNote(n.ID)
	if gotNote.FolderID == nil || *gotNote.FolderID != f1.ID {
		t.Fatalf("expected Undo to restore note to Engineering (%s), got %v", f1.ID, gotNote.FolderID)
	}

	// 2. Version History drawer ↑/↓ keyboard stepping!
	fx.app.OpenNote(n.ID)
	tt.Frame()
	fx.app.OpenHistory(n.ID)
	tt.Frame()
	if len(fx.app.historyList) < 2 {
		t.Fatalf("expected >= 2 revisions for history stepping test, got %d", len(fx.app.historyList))
	}
	initialSelected := fx.app.historySelectedID
	if initialSelected == "" {
		t.Fatalf("expected OpenHistory to pre-select newest revision")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	secondSelected := fx.app.historySelectedID
	if secondSelected == "" || secondSelected == initialSelected {
		t.Fatalf("expected KeyDown to step from %s to next revision, got %q", initialSelected, secondSelected)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if fx.app.historySelectedID != initialSelected {
		t.Fatalf("expected KeyUp to step back to %s, got %q", initialSelected, fx.app.historySelectedID)
	}

	// 3. Quick Note workspace tag suggestions & destination filter + Enter!
	qn := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	qn.Frame()
	if err := qn.Click("Add tag"); err != nil {
		t.Fatalf("click Add tag in Quick Note: %v", err)
	}
	qn.Frame()
	qn.Type("road")
	qn.Frame()
	if !qn.HasText("roadmap") {
		t.Fatalf("expected workspace tag suggestion 'roadmap' in Quick Note, texts=%v", qn.Texts())
	}
	qn.Key(0, ui.KeyTab)
	qn.Frame()
	if len(fx.app.qnTags) != 1 || fx.app.qnTags[0] != "roadmap" {
		t.Fatalf("expected Tab to accept 'roadmap' suggestion, got %v", fx.app.qnTags)
	}

	if err := qn.Click("Destination: Workspace"); err != nil {
		t.Fatalf("click Destination pill in Quick Note: %v (texts=%v)", err, qn.Texts())
	}
	qn.Frame()
	qn.Type("Eng")
	qn.Frame()
	qn.Key(0, ui.KeyEnter)
	qn.Frame()
	if fx.app.qnDestKind != qnDestFolder || fx.app.qnDestID != f1.ID {
		t.Fatalf("expected Quick Note destination filter+Enter to pick Engineering (%s), got kind=%v id=%s", f1.ID, fx.app.qnDestKind, fx.app.qnDestID)
	}
}

func TestGlobalUXRetinaVisualVerification(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_GLOBAL_AUDIT_SCREENSHOT_DIR"))
	if outDir == "" {
		t.Skip("set MOTE_GLOBAL_AUDIT_SCREENSHOT_DIR to export 2x Retina audit PNGs")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	writePNG := func(name string, img *ui.Bitmap, view func(*ui.Context), dark bool) {
		_ = img
		// Render directly via ui.Render at 2.0x scale
		rgba := ui.Render(view, 1360, 860, 2.0)
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, rgba); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
		_ = dark
	}

	for _, mode := range []state.ThemeMode{state.ThemeLight, state.ThemeDark} {
		suffix := "light"
		if mode == state.ThemeDark {
			suffix = "dark"
		}
		fx := newShellFixture(t)
		ctx := context.Background()
		_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.ThemeMode = mode })

		col, _ := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Product Roadmap"})
		dueProp, _ := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{DatabaseID: &col.ID, Name: "Target Date", Type: "date"})
		statusProp, _ := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
			DatabaseID: &col.ID,
			Name:       "Status",
			Type:       "select",
			ConfigJSON: json.RawMessage(`{"options":[{"id":"s_prog","label":"In Progress","color":"blue"},{"id":"s_done","label":"Done","color":"green"}]}`),
		})
		r1, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Native GPU Virtualization", DatabaseID: &col.ID})
		r2, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Sync Conflict Precision", DatabaseID: &col.ID})
		vProg := `"s_prog"`
		_, _ = fx.ops.SetNotePropertyValue(ctx, r1.ID, statusProp.ID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vProg})
		vDone := `"s_done"`
		_, _ = fx.ops.SetNotePropertyValue(ctx, r2.ID, statusProp.ID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &vDone})

		// Filter the default view for visual verification of embedded filter chips + controls
		_ = fx.st.Refresh(ctx)
		views := collectionViewsForDB(fx.st.Snapshot(), col.ID)
		flt := json.RawMessage(`{"match":"and","rules":[{"id":"r_vis","prop":"` + statusProp.ID + `","op":"is","value":"s_prog"}]}`)
		_, _ = fx.ops.UpdateView(ctx, views[0].ID, noteops.UpdateViewInput{FilterJSON: &flt})

		embedDoc := fmt.Sprintf(`{"type":"doc","content":[{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Q4 Engineering Plan"}]},{"type":"moteCollection","attrs":{"databaseId":%q,"title":"Product Roadmap"}}]}`, col.ID)
		hub, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Q4 Engineering Plan", ContentJSON: json.RawMessage(embedDoc)})
		_ = fx.st.Refresh(ctx)

		// Shot 1: Embedded Collection with Filter / Sort / Properties + Active Filter Chip
		fx.app.OpenNote(hub.ID)
		tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()
		tt.Frame()
		writePNG("01_embedded_col_controls_"+suffix+".png", nil, fx.app.MainView, mode == state.ThemeDark)

		// Shot 2: Collection Column Header Menu + Batch Edit Calendar Date Picker
		fx.app.OpenCollection(col.ID)
		tt.Frame()
		tt.Frame()
		cs := fx.app.colState()
		cs.selectedRows[r1.ID] = true
		cs.selectedRows[r2.ID] = true
		tt.Frame()
		_ = tt.Click("Edit property")
		tt.Frame()
		_ = tt.Click("Batch edit: " + dueProp.Name)
		tt.Frame()
		tt.Frame()
		writePNG("02_collection_batch_date_"+suffix+".png", nil, fx.app.MainView, mode == state.ThemeDark)

		// Shot 3: Template Side-Peek Editor with styled @Today token pill & check-circle icon
		fx.app.closeCollectionPopovers()
		clear(cs.selectedRows)
		tplDoc := tiptap.MarkdownToDocBytes("## Standup — @Today\n\n- Logged at @Now\n- Owner: alice@example.com")
		tpl, _ := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
			Name:         "Daily Standup",
			TitlePattern: "@Today — Standup",
			ContentJSON:  json.RawMessage(tplDoc),
		})
		_ = fx.st.Refresh(ctx)
		fx.app.openCollectionTemplateEditor(col.ID, tpl.ID, false)
		tt.Frame()
		tt.Frame()
		writePNG("03_template_token_pill_"+suffix+".png", nil, fx.app.MainView, mode == state.ThemeDark)

		fx.cleanup()
	}
}
