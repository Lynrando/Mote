package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestCollectionTemplatesSplitButtonEditorAndApplication(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	fixedNow := time.Date(2026, 11, 29, 10, 30, 0, 0, time.UTC)
	fx.ops.SetNowFunc(func() time.Time { return fixedNow })

	contentOn := true
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:           "Engineering Specs",
		Template:       "blank",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if _, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Status",
		Type: model.PropTypeStatus,
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Status: %v", err)
	}
	if _, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Priority",
		Type: model.PropTypeSelect,
		Options: []noteops.CollectionPropertyOption{
			{ID: "p0", Label: "P0", Color: "rose"},
			{ID: "p1", Label: "P1", Color: "amber"},
		},
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Priority: %v", err)
	}
	if _, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Area",
		Type: model.PropTypeMultiSelect,
		Options: []noteops.CollectionPropertyOption{
			{ID: "ed", Label: "Editor", Color: "blue"},
			{ID: "col", Label: "Collections", Color: "purple"},
		},
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Area: %v", err)
	}
	if _, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Ready",
		Type: model.PropTypeCheckbox,
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Ready: %v", err)
	}
	if _, err := fx.ops.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Owner",
		Type: model.PropTypeText,
	}); err != nil {
		t.Fatalf("CreateCollectionProperty Owner: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1480, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Open Templates Popover via the split button's right "▾" trigger -> shows empty state + Blank record + New template.
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("click Collection templates chevron: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Templates") || !tt.HasText("Blank record") || !tt.HasText("New template") {
		t.Fatalf("expected Templates popover contents, got texts=%v", tt.Texts())
	}

	// 2. Click "+ New template" -> immediately creates a template and opens structured Template Editor in Side-Peek!
	if err := tt.Click("New template"); err != nil {
		t.Fatalf("click New template: %v", err)
	}
	tt.Frame()

	cs := fx.app.colState()
	if cs.editingTemplateID == "" {
		t.Fatalf("expected Template Editor Side-Peek open after clicking New template")
	}
	tpl1ID := cs.editingTemplateID
	if !tt.HasText("You're editing a template in Engineering Specs") || !tt.HasText("Set as default") || !tt.HasText("Done") {
		t.Fatalf("expected Mote template editor banner with Collection name, Set as default, and Done; texts=%v", tt.Texts())
	}

	// 3. Edit Template Name, press Enter to focus live BlockEditor and type body text (verifies live autosave!),
	// then edit Title Pattern and pre-filled Select/Status/Multi-Select/Checkbox/Text properties.
	tt.Type("Feature Spec")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("Live edited template body")
	tt.Frame()

	// Verify BlockEditor debounced OnDirty autosave persists asynchronously to SQLite.
	deadline := time.Now().Add(2 * time.Second)
	var liveSaved *noteops.TemplateDetail
	var liveErr error
	for time.Now().Before(deadline) {
		tt.Frame()
		liveSaved, liveErr = fx.ops.GetCollectionTemplate(ctx, col.ID, tpl1ID)
		if liveErr == nil && liveSaved != nil && strings.Contains(liveSaved.Markdown, "Live edited template body") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if liveErr != nil || liveSaved == nil || !strings.Contains(liveSaved.Markdown, "Live edited template body") {
		md := ""
		if liveSaved != nil {
			md = liveSaved.Markdown
		}
		t.Fatalf("expected live BlockEditor debounced autosave on template body, got err=%v md=%q", liveErr, md)
	}

	if err := tt.Click("Template title pattern"); err != nil {
		t.Fatalf("focus Template title pattern input: %v", err)
	}
	tt.Frame()
	tt.Type("Feature Spec — @Today")
	tt.Frame()

	// Select Priority = P1 via the exact shared Collection Select popover!
	if err := tt.Click("Template property: Priority"); err != nil {
		t.Fatalf("click Template property Priority: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Option: P1"); err != nil {
		t.Fatalf("click Option P1: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	// Select Status = In progress via shared Status popover!
	if err := tt.Click("Template property: Status"); err != nil {
		t.Fatalf("click Template property Status: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Option: In progress"); err != nil {
		t.Fatalf("click Option In progress: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()

	// Set Multi-select Area = Editor + Collections via shared Multi-select popover!
	if err := tt.Click("Template property: Area"); err != nil {
		t.Fatalf("click Template property Area: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Editor"); err != nil {
		t.Fatalf("toggle Multi-select Editor: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	// Set Text Owner = "Alex"
	if err := tt.Click("Template property: Owner"); err != nil {
		t.Fatalf("click Template property Owner: %v", err)
	}
	tt.Frame()
	tt.Type("Alex")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	// Set rich TipTap body blocks on the template (simulating block editor save).
	richBody := json.RawMessage(`{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Design Overview (@Today)"}]},{"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":false},"content":[{"type":"paragraph","content":[{"type":"text","text":"Ship template editor"}]}]}]}]}`)
	if _, err := fx.ops.UpdateCollectionTemplate(ctx, col.ID, tpl1ID, noteops.UpdateCollectionTemplateInput{
		ContentJSON: &richBody,
	}); err != nil {
		t.Fatalf("UpdateCollectionTemplate body: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	tt.Frame()

	// Toggle "Set as default" inside the Template Editor banner!
	if err := tt.Click("Set as default"); err != nil {
		t.Fatalf("click Set as default in banner: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Default") {
		t.Fatalf("expected banner toggle to update to 'Default', texts=%v", tt.Texts())
	}

	// Click "Done" to close Template Editor.
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("click Done: %v", err)
	}
	tt.Frame()
	if cs.editingTemplateID != "" {
		t.Fatalf("expected Template Editor closed after clicking Done, got %q", cs.editingTemplateID)
	}

	// Verify persisted template fields in service.
	savedTpl, err := fx.ops.GetCollectionTemplate(ctx, col.ID, tpl1ID)
	if err != nil {
		t.Fatalf("GetCollectionTemplate: %v", err)
	}
	if savedTpl.Name != "Feature Spec" || savedTpl.TitlePattern != "Feature Spec — @Today" || !savedTpl.IsDefault {
		t.Fatalf("unexpected saved template metadata: %+v", savedTpl)
	}
	if savedTpl.ResolvedProperties["Priority"] != "P1" || savedTpl.ResolvedProperties["Status"] != "In progress" || savedTpl.ResolvedProperties["Owner"] != "Alex" {
		t.Fatalf("unexpected saved template properties: %+v", savedTpl.ResolvedProperties)
	}

	// 4. Click primary "+ New" ("Create record") -> MUST automatically instantiate Default template ("Feature Spec")!
	if err := tt.Click("Create record"); err != nil {
		t.Fatalf("click primary + New (Create record): %v", err)
	}
	tt.Frame()
	if cs.peekNoteID == "" {
		t.Fatalf("expected Side-Peek open for newly instantiated record")
	}
	rec1, err := fx.ops.GetNote(ctx, cs.peekNoteID)
	if err != nil {
		t.Fatalf("GetNote instantiated default: %v", err)
	}
	if rec1.Title != "Feature Spec — 2026-11-29" {
		t.Fatalf("expected default template title 'Feature Spec — 2026-11-29', got %q", rec1.Title)
	}
	if rec1.Properties["Priority"] != "P1" || rec1.Properties["Status"] != "In progress" || rec1.Properties["Owner"] != "Alex" {
		t.Fatalf("expected pre-filled properties copied onto record, got %+v", rec1.Properties)
	}
	if !strings.Contains(rec1.PlainText, "Design Overview (2026-11-29)") || !strings.Contains(rec1.PlainText, "Ship template editor") {
		t.Fatalf("expected rich block body copied with date substitution, got %q", rec1.PlainText)
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// 5. Open "▾" popover -> shows "Feature Spec" + "Default" badge -> open "..." actions -> Duplicate!
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open Collection templates popover: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Feature Spec") || !tt.HasText("Default") {
		t.Fatalf("expected Feature Spec + Default badge in popover; texts=%v", tt.Texts())
	}
	if err := tt.Click("Actions for Feature Spec"); err != nil {
		t.Fatalf("click ... on Feature Spec: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click Duplicate action: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Feature Spec (Copy)") {
		t.Fatalf("expected duplicated template 'Feature Spec (Copy)' in popover; texts=%v", tt.Texts())
	}

	// 6. Click "Blank record" inside "▾" popover -> creates blank record bypassing the Default template!
	if err := tt.Click("Blank record"); err != nil {
		t.Fatalf("click Blank record: %v", err)
	}
	tt.Frame()
	if cs.peekNoteID == "" || cs.peekNoteID == rec1.ID {
		t.Fatalf("expected new blank record in Side-Peek, got %q", cs.peekNoteID)
	}
	blankRec, err := fx.ops.GetNote(ctx, cs.peekNoteID)
	if err != nil {
		t.Fatalf("GetNote blank: %v", err)
	}
	if blankRec.Title != "" || strings.TrimSpace(blankRec.PlainText) != "" || len(blankRec.Properties) != 0 {
		t.Fatalf("expected blank record with empty title/body/properties, got title=%q plain=%q props=%+v", blankRec.Title, blankRec.PlainText, blankRec.Properties)
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// 7. Pick non-default template "Feature Spec (Copy)" from "▾" popover -> instantiates it cleanly!
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open popover for explicit pick: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Template: Feature Spec (Copy)"); err != nil {
		t.Fatalf("click Template: Feature Spec (Copy): %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if cs.peekNoteID == "" || cs.peekNoteID == blankRec.ID {
		t.Fatalf("expected newly instantiated record from copy template")
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// 8. Remove default + Delete duplicate via "..." menu -> verify "+ New" now falls back to blank record!
	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open popover for remove default & delete: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Actions for Feature Spec"); err != nil {
		t.Fatalf("open actions on Feature Spec: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Remove default"); err != nil {
		t.Fatalf("click Remove default: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Actions for Feature Spec (Copy)"); err != nil {
		t.Fatalf("open actions on copy: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete on copy: %v", err)
	}
	tt.Frame()
	fx.app.closeCollectionPopovers()
	tt.Frame()

	remaining, err := fx.ops.ListCollectionTemplates(ctx, col.ID)
	if err != nil || len(remaining) != 1 || remaining[0].IsDefault {
		t.Fatalf("expected 1 non-default template remaining, got %+v err=%v", remaining, err)
	}

	// Clicking "+ New" now creates a blank record because no default template is active!
	if err := tt.Click("Create record"); err != nil {
		t.Fatalf("click + New after clearing default: %v", err)
	}
	tt.Frame()
	afterClearRec, err := fx.ops.GetNote(ctx, cs.peekNoteID)
	if err != nil {
		t.Fatalf("GetNote after clear default: %v", err)
	}
	if afterClearRec.Title != "" {
		t.Fatalf("expected blank record after clearing default, got title=%q", afterClearRec.Title)
	}
}

func TestDemoCollectionTemplatesAndEmbeddedCollectionDropdown(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	if _, err := fx.ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	// Open "Product Roadmap" Collection and verify "+ New" applies seeded Default "Feature Spec" template!
	fx.app.OpenCollection(noteops.DemoCollectionRoadmapID)
	tt := ui.NewTesterWith(fx.app.MainView, 1480, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if err := tt.Click("Collection templates"); err != nil {
		t.Fatalf("open demo Collection templates popover: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Feature Spec") || !tt.HasText("Bug Report") || !tt.HasText("Default") {
		t.Fatalf("expected seeded Feature Spec (Default) and Bug Report in Product Roadmap popover; texts=%v", tt.Texts())
	}

	// Pick "Bug Report" from popover -> instantiates Bug Report with Priority=P0 and rich repro body!
	if err := tt.Click("Template: Bug Report"); err != nil {
		t.Fatalf("click Template: Bug Report: %v", err)
	}
	tt.Frame()
	cs := fx.app.colState()
	if cs.peekNoteID == "" {
		t.Fatalf("expected Bug Report record opened in Side-Peek")
	}
	bugRec, err := fx.ops.GetNote(ctx, cs.peekNoteID)
	if err != nil {
		t.Fatalf("GetNote bug record: %v", err)
	}
	if !strings.HasPrefix(bugRec.Title, "Bug: [Component] — ") || bugRec.Properties["Priority"] != "P0" || !strings.Contains(bugRec.PlainText, "Steps to Reproduce") {
		t.Fatalf("unexpected instantiated demo Bug Report record: title=%q props=%+v plain=%q", bugRec.Title, bugRec.Properties, bugRec.PlainText)
	}
	fx.app.closeCollectionDialogsOrPeek()
	tt.Frame()

	// Verify Embedded Collection inside "Welcome to Mote" also exposes the "▾" Embedded templates popover!
	fx.app.OpenNote(noteops.DemoNoteWelcomeID)
	ttTall := ui.NewTesterWith(fx.app.MainView, 1480, 1700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttTall.Frame()
	if err := ttTall.Click("Embedded templates"); err != nil {
		t.Fatalf("click Embedded templates chevron inside Welcome to Mote: %v (texts=%v)", err, ttTall.Texts())
	}
	ttTall.Frame()
	if !ttTall.HasText("Feature Spec") || !ttTall.HasText("Bug Report") {
		t.Fatalf("expected Feature Spec & Bug Report in embedded collection templates popover; texts=%v", ttTall.Texts())
	}

	// Click "Template: Feature Spec" inside embedded popover -> instantiates Feature Spec & opens Side-Peek in place over RouteNote!
	if err := ttTall.Click("Template: Feature Spec"); err != nil {
		t.Fatalf("click Template: Feature Spec from embedded popover: %v", err)
	}
	ttTall.Frame()
	if fx.app.CurrentRoute() != RouteNote || fx.app.colState().peekNoteID == "" {
		t.Fatalf("expected RouteNote + in-place Side-Peek open after embedded template instantiation, route=%v peek=%q", fx.app.CurrentRoute(), fx.app.colState().peekNoteID)
	}
	embedInst, err := fx.ops.GetNote(ctx, fx.app.colState().peekNoteID)
	if err != nil {
		t.Fatalf("GetNote embedded instantiated spec: %v", err)
	}
	if !strings.HasPrefix(embedInst.Title, "Feature Spec — ") || embedInst.Properties["Priority"] != "P1" || !strings.Contains(embedInst.PlainText, "Rollout Checklist") {
		t.Fatalf("unexpected embedded instantiated Feature Spec: title=%q props=%+v plain=%q", embedInst.Title, embedInst.Properties, embedInst.PlainText)
	}
}
