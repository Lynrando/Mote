package shell

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestTemplateUXZeroJitterBlankNoteAndInPlaceApplyWithUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 29, 9, 45, 0, 0, time.UTC)
	fx.ops.SetNowFunc(func() time.Time { return fixedNow })

	tags := []string{"sync"}
	_, err := fx.ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		Name:         "Weekly Sync",
		Scope:        "note",
		TitlePattern: "Weekly Sync — @Today",
		Content:      "## Agenda\n\n- [ ] Ship polish",
		Tags:         &tags,
	})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	// 1. Open blank note: verify calm Footer template strip (zero permanent "x" delete buttons)
	// and 0pt vertical jump on Document title when typing the first character.
	fx.app.CreateNoteAndOpen(nil)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Templates") || !tt.HasText("Use template Weekly Sync") {
		t.Fatalf("expected blank-note Templates footer strip, texts=%v", tt.Texts())
	}
	if tt.HasText("Remove template Weekly Sync") {
		t.Fatalf("resting blank-note template pill must not expose permanent delete x button")
	}

	titleBefore, ok := tt.Find("Document title")
	if !ok {
		t.Fatalf("expected Document title input on blank note")
	}
	tt.Type("A")
	tt.Frame()
	tt.Frame()
	titleAfter, ok := tt.Find("Document title")
	if !ok {
		t.Fatalf("expected Document title input after typing")
	}
	if titleBefore.Y != titleAfter.Y {
		t.Fatalf("expected 0pt vertical shift on Document title when blank-note templates vanish, got before=%.1f after=%.1f", titleBefore.Y, titleAfter.Y)
	}
	if tt.HasText("Use template Weekly Sync") {
		t.Fatalf("expected blank-note template strip to hide after typing title")
	}

	// 2. Open fresh blank note -> apply template IN-PLACE (preserves exact Note UUID) -> Undo reverts cleanly to blank!
	fx.app.CreateNoteAndOpen(nil)
	blankID := fx.app.CurrentTarget().ID
	tt.Frame()
	tt.Frame()

	if err := tt.Click("Use template Weekly Sync"); err != nil {
		t.Fatalf("click Use template Weekly Sync: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()

	if gotID := fx.app.CurrentTarget().ID; gotID != blankID {
		t.Fatalf("expected in-place template application to keep blank note ID %s, got %s", blankID, gotID)
	}
	applied, err := fx.ops.GetNote(ctx, blankID)
	if err != nil {
		t.Fatalf("GetNote after apply: %v", err)
	}
	if applied.Title != "Weekly Sync — 2026-11-29" {
		t.Fatalf("expected resolved title 'Weekly Sync — 2026-11-29', got %q", applied.Title)
	}
	if len(applied.Tags) != 1 || applied.Tags[0] != "sync" {
		t.Fatalf("expected pre-filled #sync tag applied, got %+v", applied.Tags)
	}
	if !strings.Contains(applied.PlainText, "Ship polish") {
		t.Fatalf("expected template body applied, got %q", applied.PlainText)
	}

	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after applying note template: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	reverted, err := fx.ops.GetNote(ctx, blankID)
	if err != nil {
		t.Fatalf("GetNote after Undo: %v", err)
	}
	if reverted.Title != "" || strings.TrimSpace(reverted.PlainText) != "" || len(reverted.Tags) != 0 {
		t.Fatalf("expected blank note reverted after Undo, got title=%q plain=%q tags=%+v", reverted.Title, reverted.PlainText, reverted.Tags)
	}
}

func TestTemplateUXNoteTemplateLifecycleFromSidebarPlusAndCmdK(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 29, 14, 15, 0, 0, time.UTC)
	fx.ops.SetNowFunc(func() time.Time { return fixedNow })

	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. When 0 note templates exist, Sidebar "+" hides "From template" to keep creation calm;
	// creating the first note template works directly from Cmd+K ("New Note Template").
	if err := tt.Click("New"); err != nil {
		t.Fatalf("click Sidebar + New: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if tt.HasText("From template") || tt.HasText("New from template") {
		t.Fatalf("expected 'From template' hidden in Sidebar + menu when 0 templates exist, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	fx.app.OpenCommandSearch()
	tt.Frame()
	tt.Type("New Note Template")
	tt.Frame()
	if err := tt.Click("New Note Template"); err != nil {
		t.Fatalf("click New Note Template in Cmd+K: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()

	cs := fx.app.colState()
	if cs.editingTemplateID == "" || cs.tplEditDBID != "" {
		t.Fatalf("expected standalone Note Template Side-Peek open, editing=%q dbID=%q", cs.editingTemplateID, cs.tplEditDBID)
	}
	if !tt.HasText("Editing note template") || !tt.HasText("Use template") {
		t.Fatalf("expected Note Template Side-Peek banner & Use template button, texts=%v", tt.Texts())
	}

	// 2. Edit Template name, body (with inline @tod -> @Today), Title pattern (via inline @tod -> @Today autocomplete), and inline #tags!
	tt.Type("Design Brief")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("Core problem statement (@Today)")
	tt.Frame()

	if err := tt.Click("Template title pattern"); err != nil {
		t.Fatalf("click Template title pattern: %v", err)
	}
	tt.Frame()
	tt.Type("Brief — @tod")
	tt.Frame()
	if !cs.tplPatMentionOpen {
		t.Fatalf("expected inline @ mention autocomplete popover open for 'Brief — @tod'")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cs.tplEditTitlePattern != "Brief — @Today" {
		t.Fatalf("expected @tod + Enter to autocomplete 'Brief — @Today', got %q", cs.tplEditTitlePattern)
	}
	if !tt.HasText("Preview:") || !tt.HasText("Brief — 2026-11-29") {
		t.Fatalf("expected live resolved preview 'Brief — 2026-11-29', texts=%v", tt.Texts())
	}

	if err := tt.Click("Add template tag"); err != nil {
		t.Fatalf("click Add template tag: %v", err)
	}
	tt.Frame()
	tt.Type("design")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	// 3. Click "Use template" right from banner -> instantiates standalone Note in 1 step!
	if err := tt.Click("Use template"); err != nil {
		t.Fatalf("click Use template in banner: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected RouteNote after Use template, got %v", fx.app.CurrentRoute())
	}
	createdNote, err := fx.ops.GetNote(ctx, fx.app.CurrentTarget().ID)
	if err != nil {
		t.Fatalf("GetNote instantiated from Note Template: %v", err)
	}
	if createdNote.Title != "Brief — 2026-11-29" {
		t.Fatalf("expected title 'Brief — 2026-11-29', got %q", createdNote.Title)
	}
	if len(createdNote.Tags) != 1 || createdNote.Tags[0] != "design" {
		t.Fatalf("expected #design tag on instantiated note, got %+v", createdNote.Tags)
	}
	if !strings.Contains(createdNote.PlainText, "Core problem statement") {
		t.Fatalf("expected body copied from template, got %q", createdNote.PlainText)
	}

	// 4. Sidebar "+" -> "From template" -> "Actions for Design Brief" -> "Duplicate"!
	if err := tt.Click("New"); err != nil {
		t.Fatalf("reopen Sidebar + New: %v", err)
	}
	tt.Frame()
	if err := tt.Click("From template"); err != nil {
		t.Fatalf("reopen From template: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Actions for Design Brief"); err != nil {
		t.Fatalf("click Actions for Design Brief: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click Duplicate on Design Brief: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Design Brief (Copy)") {
		t.Fatalf("expected duplicated 'Design Brief (Copy)' in submenu, texts=%v", tt.Texts())
	}
	fx.app.closeAllMenus()
	tt.Frame()

	// 5. Cmd+K searching "template" surfaces "New Note Template" and "Edit template: Design Brief"!
	fx.app.OpenCommandSearch()
	tt.Frame()
	tt.Type("template")
	tt.Frame()
	if !tt.HasText("Edit template: Design Brief") {
		t.Fatalf("expected Cmd+K to surface 'Edit template: Design Brief', texts=%v", tt.Texts())
	}
}

func TestTemplateUXCollectionRecordSaveAsTemplateZeroReflowSubmenuKeyboardAndDynamicDate(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	fx.ops.SetNowFunc(func() time.Time { return fixedNow })

	contentOn := true
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:           "Launch Tracker",
		Template:       "blank",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dueProp, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Target Date",
		Type: model.PropTypeDate,
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Date: %v", err)
	}
	rec, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Sprint Kickoff",
		DatabaseID: &col.ID,
		Content:    "- [ ] Review scope",
	})
	if err != nil {
		t.Fatalf("CreateNote record: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Open Record Side-Peek -> click "Save as template" -> immediately opens Collection Template Side-Peek!
	fx.app.openCollectionSidePeek(rec.ID, false)
	tt.Frame()
	if err := tt.Click("Save as template"); err != nil {
		t.Fatalf("click Save as template in Record Side-Peek: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()

	cs := fx.app.colState()
	if cs.editingTemplateID == "" || cs.tplEditDBID != col.ID {
		t.Fatalf("expected Collection Template Side-Peek open after Save as template, editing=%q dbID=%q", cs.editingTemplateID, cs.tplEditDBID)
	}

	// 2. Set Date property to dynamic "@Today" -> displays friendly @Today + when created -> Use template resolves date dynamically!
	if err := tt.Click("Template property: " + dueProp.Name); err != nil {
		t.Fatalf("click Template property Target Date: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Date when created"); err != nil {
		t.Fatalf("click @Today (Date when created) in Date Picker: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("@Today") || !tt.HasText("when created") {
		t.Fatalf("expected '@Today' + 'when created' label on template date property, texts=%v", tt.Texts())
	}
	if err := tt.Click("Use template"); err != nil {
		t.Fatalf("click Use template in Collection Template banner: %v", err)
	}
	tt.Frame()
	if cs.peekNoteID == "" || cs.peekNoteID == rec.ID {
		t.Fatalf("expected newly instantiated record open in Side-Peek, got %q", cs.peekNoteID)
	}
	instRec, err := fx.ops.GetNote(ctx, cs.peekNoteID)
	if err != nil {
		t.Fatalf("GetNote instantiated record: %v", err)
	}
	if instRec.Properties[dueProp.Name] != "2026-11-29" {
		t.Fatalf("expected dynamic Target Date resolved to '2026-11-29', got %+v", instRec.Properties)
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// 3. Collection Templates canonical popover: opening "Actions for Sprint Kickoff" causes 0pt vertical reflow on "Blank record"!
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open Collection templates menu: %v", err)
	}
	tt.Frame()
	blankBefore, ok := tt.Find("Blank record")
	if !ok {
		t.Fatalf("expected Blank record item in Collection templates menu")
	}
	if err := tt.Click("Actions for Sprint Kickoff"); err != nil {
		t.Fatalf("open floating actions submenu for Sprint Kickoff: %v", err)
	}
	tt.Frame()
	blankAfter, ok := tt.Find("Blank record")
	if !ok {
		t.Fatalf("expected Blank record item still present with submenu open")
	}
	if blankBefore.Y != blankAfter.Y {
		t.Fatalf("expected 0pt vertical reflow on Blank record when opening template actions submenu, before=%.1f after=%.1f", blankBefore.Y, blankAfter.Y)
	}
	if !tt.HasText("Edit") || !tt.HasText("Duplicate") || !tt.HasText("Delete") {
		t.Fatalf("expected floating actions submenu items, texts=%v", tt.Texts())
	}

	// 4. Keyboard navigation in Collection templates menu: Down + Enter instantiates first template!
	fx.app.closeCollectionPopovers()
	tt.Frame()
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("reopen Collection templates for keyboard test: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cs.peekNoteID == "" || cs.peekNoteID == instRec.ID {
		t.Fatalf("expected keyboard Down+Enter to instantiate template into Side-Peek, got %q", cs.peekNoteID)
	}
}

func TestTemplateUXRedesign2xRetinaVisualDump(t *testing.T) {
	outDir := os.Getenv("MOTE_TEMPLATE_VISUAL_DUMP")
	if strings.TrimSpace(outDir) == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 29, 10, 30, 0, 0, time.UTC)
	fx.ops.SetNowFunc(func() time.Time { return fixedNow })

	contentOn := true
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:           "Product Roadmap",
		Template:       "tasks",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	dueProp, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Target Date",
		Type: model.PropTypeDate,
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty Date: %v", err)
	}
	tplTags := []string{"spec", "q4"}
	tplProps := map[string]model.TemplatePropertyDraft{
		dueProp.ID: {ValueType: model.PropTypeDate, ValueJSON: `"@Today"`},
	}
	tpl1, err := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Feature Spec",
		TitlePattern: "Feature Spec — @Today",
		Content:      "## Overview\n\nDescribe the goal and key milestones.\n\n- [ ] Design review\n- [ ] Implementation",
		Tags:         &tplTags,
		Properties:   &tplProps,
		IsDefault:    true,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate Feature Spec: %v", err)
	}
	if _, err := fx.ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:         "Bug Report",
		TitlePattern: "Bug — @Today",
		Content:      "## Steps to Reproduce\n\n1. Open workspace",
	}); err != nil {
		t.Fatalf("CreateCollectionTemplate Bug Report: %v", err)
	}

	ntags := []string{"sync"}
	if _, err := fx.ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		Name:         "Weekly Sync",
		Scope:        "note",
		TitlePattern: "Weekly Sync — @Today",
		Content:      "## Agenda\n\n- [ ] Highlights",
		Tags:         &ntags,
	}); err != nil {
		t.Fatalf("CreateTemplate Weekly Sync: %v", err)
	}
	if _, err := fx.ops.CreateTemplate(ctx, noteops.CreateTemplateInput{
		Name:         "Design Review",
		Scope:        "note",
		TitlePattern: "Design Review — @Today",
		Content:      "## Context\n\nKey tradeoffs",
	}); err != nil {
		t.Fatalf("CreateTemplate Design Review: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	saveShot := func(tt *ui.Tester, filename string) {
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, filename))
		if err != nil {
			t.Fatalf("create %s: %v", filename, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", filename, err)
		}
	}

	for _, mode := range []struct {
		name  string
		theme contracts.ThemeMode
		dark  bool
	}{
		{"light", contracts.ThemeLight, false},
		{"dark", contracts.ThemeDark, true},
	} {
		fx.app.SetThemeMode(mode.theme)
		tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
			Dark:        mode.dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)

		// 1. Collection Templates canonical menu + floating Actions submenu (0pt reflow)
		fx.app.OpenCollection(col.ID)
		tt.Frame()
		if err := tt.Click("Collection templates"); err != nil {
			t.Fatalf("[%s] click Collection templates: %v", mode.name, err)
		}
		tt.Frame()
		if err := tt.Click("Actions for Feature Spec"); err != nil {
			t.Fatalf("[%s] click Actions for Feature Spec: %v", mode.name, err)
		}
		tt.Move(4, 4)
		saveShot(tt, "01_col_tpl_menu_submenu_"+mode.name+".png")
		fx.app.closeCollectionPopovers()
		tt.Frame()

		// 2. Unified Template Side-Peek Editor (human-readable chips, preview, #tags, "Today when created", banner)
		fx.app.openCollectionTemplateEditor(col.ID, tpl1.ID, false)
		tt.Move(4, 4)
		saveShot(tt, "02_tpl_sidepeek_editor_"+mode.name+".png")
		fx.app.closeCollectionTemplateEditor()
		tt.Frame()

		// 3. Blank Note with calm bottom Templates footer + Sidebar "+ -> From template" submenu open
		fx.app.CreateNoteAndOpen(nil)
		tt.Frame()
		if err := tt.Click("New"); err != nil {
			t.Fatalf("[%s] click Sidebar + New: %v", mode.name, err)
		}
		tt.Frame()
		if err := tt.Click("From template"); err != nil {
			t.Fatalf("[%s] click From template: %v", mode.name, err)
		}
		tt.Move(4, 4)
		saveShot(tt, "03_note_tpl_plus_menu_and_blank_"+mode.name+".png")
		fx.app.closeAllMenus()
		tt.Frame()
	}
}
