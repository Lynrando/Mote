package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestNoteTagsHeaderAddAutocompleteRemoveAndUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Existing seeded tags render as quiet inline #tag chips right below the Title.
	if !tt.HasText("#架构") || !tt.HasText("#原生GPU") {
		t.Fatalf("expected seeded note tags #架构 and #原生GPU in Note header; texts=%v", tt.Texts())
	}

	// 2. Click "+ Tag" ("Add tag"), type a new tag, press Enter -> persisted & shown immediately.
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("Click Add tag failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !fx.app.isNoteTagEditorOpen() {
		t.Fatal("expected inline note tag editor to open after clicking Add tag")
	}
	// Floating autocomplete popover should offer existing workspace tag "图形学" (from fx.note2ID).
	if !tt.HasText("图形学") {
		t.Fatalf("expected autocomplete dropdown to suggest workspace tag 图形学; texts=%v", tt.Texts())
	}

	// Type a brand-new tag and submit with Enter.
	tt.Type("产品设计")
	tt.Frame()
	if !tt.HasText("Create #产品设计") {
		t.Fatalf("expected autocomplete dropdown to show 'Create #产品设计'; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	detail, err := fx.ops.GetNote(context.Background(), fx.richNoteID)
	if err != nil {
		t.Fatalf("GetNote after add tag: %v", err)
	}
	if !slices.Contains(detail.Tags, "产品设计") {
		t.Fatalf("expected 产品设计 persisted on note, got tags=%v", detail.Tags)
	}
	if !tt.HasText("#产品设计") {
		t.Fatalf("expected #产品设计 rendered in Note header; texts=%v", tt.Texts())
	}

	// 3. Pick an existing workspace tag ("图形学") directly from the floating autocomplete popover!
	// Because the input stays open after Enter, autocomplete now lists "图形学".
	if err := tt.Click("Add #图形学"); err != nil {
		t.Fatalf("Click autocomplete suggestion Add #图形学 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	detail, err = fx.ops.GetNote(context.Background(), fx.richNoteID)
	if err != nil {
		t.Fatalf("GetNote after autocomplete click: %v", err)
	}
	if !slices.Contains(detail.Tags, "图形学") {
		t.Fatalf("expected 图形学 added via autocomplete click, got tags=%v", detail.Tags)
	}

	// Esc dismisses the inline tag editor cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.isNoteTagEditorOpen() {
		t.Fatal("expected Esc to close inline note tag editor")
	}

	// 4. Remove a tag via its reserved × button -> removed immediately + Undo toast restores it!
	if err := tt.Click("Remove #产品设计"); err != nil {
		t.Fatalf("Click Remove #产品设计 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	detail, err = fx.ops.GetNote(context.Background(), fx.richNoteID)
	if err != nil {
		t.Fatalf("GetNote after remove tag: %v", err)
	}
	if slices.Contains(detail.Tags, "产品设计") {
		t.Fatalf("expected 产品设计 removed after clicking ×, got tags=%v", detail.Tags)
	}
	if !tt.HasText("Removed #产品设计") {
		t.Fatalf("expected undo toast 'Removed #产品设计'; texts=%v", tt.Texts())
	}

	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("Click Undo on tag removal toast failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	detail, err = fx.ops.GetNote(context.Background(), fx.richNoteID)
	if err != nil {
		t.Fatalf("GetNote after undo remove tag: %v", err)
	}
	if !slices.Contains(detail.Tags, "产品设计") {
		t.Fatalf("expected 产品设计 restored after Undo, got tags=%v", detail.Tags)
	}

	// 5. Clicking a #tag chip in the Note header navigates straight to NavTag browse view.
	if err := tt.Click("#架构"); err != nil {
		t.Fatalf("Click #架构 chip failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := fx.app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "架构" {
		t.Fatalf("expected NavTag(架构) after clicking #架构 chip, got %+v", got)
	}

	// 6. Untagged note keeps a quiet single-row header (Add tag paired beside Add comment, no chip clutter).
	untagged, err := fx.ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title: "Quiet Untagged Note",
	})
	if err != nil {
		t.Fatalf("CreateNote untagged: %v", err)
	}
	_ = fx.st.Refresh(context.Background())
	fx.app.OpenNote(untagged.ID)
	tt.Frame()
	tt.Frame()
	if tt.HasText("Remove #架构") || tt.HasText("Remove #产品设计") {
		t.Fatalf("expected untagged note header not to show tag chips; texts=%v", tt.Texts())
	}
	for _, acc := range tt.AccessAll() {
		if strings.HasPrefix(acc.Name, "Remove #") {
			t.Fatalf("expected untagged note header to have 0 tag chips, found %q", acc.Name)
		}
	}
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("Click Add tag on untagged note failed: %v", err)
	}
	tt.Frame()
	// Also test keyboard ↓ + Enter selection from autocomplete when draft is empty!
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	// And comma-commit of a brand-new tag.
	tt.Type("fresh,")
	tt.Frame()
	tt.Frame()
	// Clicking outside onto the note canvas auto-dismisses the inline tag editor.
	tt.ClickAt(640, 420)
	tt.Frame()
	tt.Frame()
	if fx.app.isNoteTagEditorOpen() {
		t.Fatal("expected clicking outside to close inline note tag editor")
	}
	detail, err = fx.ops.GetNote(context.Background(), untagged.ID)
	if err != nil {
		t.Fatalf("GetNote untagged after comma tag: %v", err)
	}
	if !slices.Contains(detail.Tags, "fresh") || len(detail.Tags) < 2 {
		t.Fatalf("expected both keyboard-picked tag and comma-committed tag 'fresh' on previously untagged note, got %v", detail.Tags)
	}
}

func TestTagsSidebarHomeFilterBreadcrumbAndCommandPalette(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_TAGS_VERIFY_DIR"))
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()

	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	seedRes, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{})
	if err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	if seedRes.NotesCreated == 0 {
		t.Fatalf("unexpected SeedDemoResult: %+v", seedRes)
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.DemoSeeded = true
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	defer st.Close()

	app := NewApp(st)
	defer app.Close()

	const winW, winH = 1280, 860
	newRetinaTester := func(dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		theme.SetDark(dark)
		ttr := ui.NewTesterWith(app.MainView, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		ttr.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		ttr.SetScale(2.0)
		ttr.Frame()
		ttr.Frame()
		return ttr
	}

	tt := newRetinaTester(false)

	// 1. Home view shows Sidebar "Tags" section + compact #welcome / #showcase chips on Welcome card.
	if !tt.HasText("Tags") {
		t.Fatalf("expected Sidebar Tags section on Demo Workspace; texts=%v", tt.Texts())
	}
	if !tt.HasText("#welcome") || !tt.HasText("#showcase") {
		t.Fatalf("expected Welcome to Mote card to render #welcome and #showcase pills; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "01_home_tags_light.png", tt.Image())
	}

	// 2. Click "#architecture" in Sidebar -> filters to NavTag("architecture") with breadcrumb & All notes button.
	if err := tt.Click("#architecture"); err != nil {
		t.Fatalf("Click Sidebar #architecture failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "architecture" {
		t.Fatalf("expected NavTag(architecture), got %+v", got)
	}
	if !tt.HasText("#architecture") || !tt.HasText("All notes") {
		t.Fatalf("expected Topbar breadcrumb #architecture and 'All notes' clear button; texts=%v", tt.Texts())
	}
	if !tt.HasText("Rendering & Math Spec") {
		t.Fatalf("expected Rendering & Math Spec in #architecture filtered view; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "05_tag_browse_light.png", tt.Image())
	}

	// Clicking "All notes" clears tag filter back to Home.
	if err := tt.Click("All notes"); err != nil {
		t.Fatalf("Click All notes failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavHome {
		t.Fatalf("expected NavHome after clicking All notes, got %+v", got)
	}

	// Clicking active Sidebar tag toggles back to Home too.
	app.OpenTag("design")
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "design" {
		t.Fatalf("expected NavTag(design), got %+v", got)
	}
	if err := tt.Click("#design"); err != nil {
		t.Fatalf("Click active Sidebar #design failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavHome {
		t.Fatalf("expected toggling active Sidebar tag to return to NavHome, got %+v", got)
	}

	// 3. Command Palette (⌘K) supports searching & jumping to #tags.
	app.OpenCommandSearch()
	tt.Frame()
	tt.Type("#canv")
	tt.Frame()
	if !tt.HasText("#canvas") {
		t.Fatalf("expected Command Palette to surface #canvas for '#canv'; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "canvas" {
		t.Fatalf("expected Enter on #canvas in Command Palette to open NavTag(canvas), got %+v", got)
	}

	// 4. Open Welcome to Mote note and capture Note View + Autocomplete Light & Dark screenshots when requested.
	app.OpenNote(noteops.DemoNoteWelcomeID)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("#welcome") || !tt.HasText("#showcase") {
		t.Fatalf("expected Welcome to Mote header to render #welcome and #showcase; texts=%v", tt.Texts())
	}
	if outDir != "" {
		// Open inline tag editor so visual inspection covers both chips and floating autocomplete popover.
		if err := tt.Click("Add tag"); err != nil {
			t.Fatalf("Click Add tag on Welcome note failed: %v", err)
		}
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, "03_note_tags_light.png", tt.Image())

		// Switch to Dark mode and capture matching 2x Retina screenshots!
		ttDark := newRetinaTester(true)
		saveRetinaPNG(t, outDir, "04_note_tags_dark.png", ttDark.Image())

		app.closeNoteTagEditor()
		app.OpenHome()
		ttDark.Frame()
		ttDark.Frame()
		saveRetinaPNG(t, outDir, "02_home_tags_dark.png", ttDark.Image())

		app.OpenTag("architecture")
		ttDark.Frame()
		ttDark.Frame()
		saveRetinaPNG(t, outDir, "06_tag_browse_dark.png", ttDark.Image())

		app.SetThemeMode(contracts.ThemeLight)
		theme.SetDark(false)
	}

	// 5. Collapsing Sidebar Tags section hides tag rows cleanly.
	app.OpenHome()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("Click Sidebar Tags collapse header failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("architecture") {
		t.Fatalf("expected collapsed Sidebar Tags section to hide tag rows; texts=%v", tt.Texts())
	}
}
