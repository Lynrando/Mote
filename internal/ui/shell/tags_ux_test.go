package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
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

	// 1. Existing seeded tags render as calm inline #tag chips right below the Title.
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

	// 6. Untagged note keeps a calm single-row header (Add tag paired beside Add comment, no chip clutter).
	untagged, err := fx.ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title: "Calm Untagged Note",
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

	_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })
	tt := newRetinaTester(false)

	// 1. Home view shows single-row Sidebar "Tags" nav item (Option A) + compact #welcome / #showcase chips on Welcome card.
	if !tt.HasText("Tags") {
		t.Fatalf("expected Sidebar Tags nav row on Demo Workspace; texts=%v", tt.Texts())
	}
	if !tt.HasText("#welcome") || !tt.HasText("#showcase") {
		t.Fatalf("expected Welcome to Mote card to render #welcome and #showcase pills; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "01_home_tags_light.png", tt.Image())
	}

	// 2. Click "Tags" in Sidebar -> opens dedicated Tags index view (NavTags), then click "#architecture" -> NavTag("architecture").
	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("Click Sidebar Tags failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTags {
		t.Fatalf("expected NavTags after clicking Sidebar Tags, got %+v", got)
	}
	if err := tt.Click("#architecture"); err != nil {
		t.Fatalf("Click #architecture in Tags index view failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "architecture" {
		t.Fatalf("expected NavTag(architecture), got %+v", got)
	}
	if !tt.HasText("#architecture") || !tt.HasText("Rename tag") || !tt.HasText("Delete tag") {
		t.Fatalf("expected #architecture heading with Rename tag and Delete tag controls; texts=%v", tt.Texts())
	}
	if tt.HasText("All notes") || tt.HasText("All tags") {
		t.Fatalf("expected duplicate 'All tags' / 'All notes' buttons removed in favor of topbar breadcrumbs; texts=%v", tt.Texts())
	}
	if !tt.HasText("Rendering & Math Spec") {
		t.Fatalf("expected Rendering & Math Spec in #architecture filtered view; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "05_tag_browse_light.png", tt.Image())
	}

	// Clicking topbar breadcrumb "Tags" returns cleanly to the Tags index view (NavTags).
	var clickTopbarCrumb = func(name string) {
		for _, n := range tt.AccessAll() {
			if n.Name == name && n.Bounds.Y < HeaderH && n.Bounds.X > 200 {
				tt.ClickAt(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
				return
			}
		}
		t.Fatalf("missing topbar breadcrumb %q; access=%+v", name, tt.AccessAll())
	}
	clickTopbarCrumb("Tags")
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTags {
		t.Fatalf("expected NavTags after clicking topbar Tags breadcrumb, got %+v", got)
	}

	// Clicking topbar breadcrumb "Workspace" from a tag view returns to Workspace root.
	app.OpenTag("design")
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "design" {
		t.Fatalf("expected NavTag(design), got %+v", got)
	}
	clickTopbarCrumb("Workspace")
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavHome {
		t.Fatalf("expected NavHome after clicking topbar Workspace breadcrumb, got %+v", got)
	}

	// 3. Command Palette (⌘K) supports searching & jumping to #tags without double "# #tag".
	app.OpenCommandSearch()
	tt.Frame()
	tt.Type("#canv")
	tt.Frame()
	if !tt.HasText("canvas") {
		t.Fatalf("expected Command Palette to surface hash icon + 'canvas'; texts=%v", tt.Texts())
	}
	for _, it := range app.buildSearchItems(app.st.Snapshot(), app.st.Prefs()) {
		if it.key == "tag-canvas" && (it.title != "canvas" || it.icon != "hash") {
			t.Fatalf("expected tag-canvas row without leading '#' (hash icon instead), got %+v", it)
		}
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

	// 5. Option A: On Home, Sidebar keeps a single-row "Tags" item without expanding individual tag rows,
	//    and clicking "Tags" opens the dedicated Tags index view with live filtering.
	app.OpenHome()
	tt.Frame()
	tt.Frame()
	if tt.HasText("#architecture") {
		t.Fatalf("expected Option A sidebar not to expand #architecture row on Home; texts=%v", tt.Texts())
	}
	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("Click Sidebar Tags nav item failed: %v", err)
	}
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTags {
		t.Fatalf("expected NavTags after clicking Tags, got %+v", got)
	}
	if !tt.HasText("#architecture") || !tt.HasText("10 tags") {
		t.Fatalf("expected Tags index view to render all 10 tags; texts=%v", tt.Texts())
	}
}

func TestChromaticTagColorsAndUXBatchRetinaVisualAudit(t *testing.T) {
	// 1. Verify design.TagColors always produces chromatic (non-gray) colors in Light & Dark modes,
	//    even when colorHint is empty or legacy "slate".
	for _, dark := range []bool{false, true} {
		theme.SetDark(dark)
		neutralBg, neutralFg, _ := design.SemanticTagColors("slate")
		for _, sample := range []struct {
			label string
			hint  string
		}{
			{"架构", "slate"},
			{"原生GPU", ""},
			{"welcome", "emerald"},
			{"roadmap", "violet"},
			{"design", "teal"},
			{"mcp", "orange"},
		} {
			bg, fg, dot := design.TagColors(sample.label, sample.hint)
			if bg == neutralBg && fg == neutralFg {
				t.Fatalf("expected chromatic TagColors for (%q, %q) dark=%v, got neutral gray", sample.label, sample.hint, dark)
			}
			if dot.A == 0 {
				t.Fatalf("expected non-transparent dot color for (%q, %q) dark=%v", sample.label, sample.hint, dark)
			}
		}
	}
	theme.SetDark(false)

	outDir := strings.TrimSpace(os.Getenv("MOTE_UX_BATCH_VERIFY_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir outDir: %v", err)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a rich showcase note with 4 colorful tags + Callout inline comment + paragraph inline comment!
	noteJSON := []byte(`{"type":"doc","content":[` +
		`{"type":"callout","attrs":{"variant":"info","emoji":"🤖"},"content":[{"type":"paragraph","content":[` +
		`{"type":"text","marks":[{"type":"bold"}],"text":"Auto-direct transport: "},` +
		`{"type":"text","text":"When Mote desktop is open, CLI & MCP commands sync over local HTTP + SSE; "},` +
		`{"type":"text","marks":[{"type":"comment","attrs":{"threadId":"th_callout_vis"}}],"text":"when closed, they fall back seamlessly to direct SQLite WAL access."},` +
		`{"type":"text","text":""}]}]},` +
		`{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"End-to-End Encrypted Sync"}]},` +
		`{"type":"paragraph","content":[` +
		`{"type":"text","text":"Every synced chunk and attachment is encrypted with "},` +
		`{"type":"text","marks":[{"type":"comment","attrs":{"threadId":"th_para_vis"}}],"text":"XChaCha20-Poly1305 and Argon2id"},` +
		`{"type":"text","text":" before leaving your machine, while local SQLite remains instant and plaintext."}]}` +
		`]}`)

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Mote Architecture & Sync",
		ContentJSON: noteJSON,
		Tags:        []string{"架构", "原生GPU", "sync", "design"},
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		ID:     "th_callout_vis",
		NoteID: note.ID,
		Scope:  model.CommentScopeInline,
		Quote:  "when closed, they fall back seamlessly to direct SQLite WAL access.",
		Author: "You",
		Body:   "Verify direct SQLite WAL fallback latency stays under 5ms.",
	}); err != nil {
		t.Fatalf("CreateCommentThread 1: %v", err)
	}
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		ID:     "th_para_vis",
		NoteID: note.ID,
		Scope:  model.CommentScopeInline,
		Quote:  "XChaCha20-Poly1305 and Argon2id",
		Author: "You",
		Body:   "Confirmed 64 MiB Argon2id KDF + 160-bit recovery key.",
	}); err != nil {
		t.Fatalf("CreateCommentThread 2: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenNote(note.ID)

	newShot := func(w, h int, dark bool) *ui.Tester {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, w, h, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		tt.Frame()
		return tt
	}

	// A. Wide Note view (1360x860 @2x): colorful #tags + side-by-side right-margin comment cards!
	ttWideLight := newShot(1360, 860, false)
	saveRetinaPNG(t, outDir, "01_wide_tags_margin_comments_light.png", ttWideLight.Image())
	ttWideDark := newShot(1360, 860, true)
	saveRetinaPNG(t, outDir, "02_wide_tags_margin_comments_dark.png", ttWideDark.Image())

	// A2. Hover over the first margin comment card message to verify single Edit + Delete on hover,
	//     then click "Edit comment" to verify clean inline editor (Cancel + Save only; hidden pencil/trash/Reply…).
	ttWideHover := newShot(1360, 860, false)
	// First margin comment card sits in the right margin rail beside the callout (~x=1220, y=285).
	ttWideHover.Move(1220, 285)
	ttWideHover.Frame()
	ttWideHover.Frame()
	if _, ok := ttWideHover.Access("Edit comment"); !ok {
		// Fallback: locate the message body text bounds dynamically if coordinates shift.
		for _, a := range ttWideHover.AccessAll() {
			if strings.Contains(a.Name, "Verify direct SQLite WAL") {
				ttWideHover.Move(a.Bounds.X+20, a.Bounds.Y+10)
				ttWideHover.Frame()
				ttWideHover.Frame()
				break
			}
		}
	}
	saveRetinaPNG(t, outDir, "09_comment_card_hover_actions_light.png", ttWideHover.Image())
	if _, ok := ttWideHover.Access("Edit comment"); !ok {
		t.Fatalf("expected hover-revealed 'Edit comment' button on margin comment message; accs=%+v", ttWideHover.AccessAll())
	}
	if err := ttWideHover.Click("Edit comment"); err != nil {
		t.Fatalf("click 'Edit comment' failed: %v", err)
	}
	ttWideHover.Frame()
	ttWideHover.Frame()
	saveRetinaPNG(t, outDir, "10_comment_card_editing_light.png", ttWideHover.Image())
	if !ttWideHover.HasText("Cancel") || !ttWideHover.HasText("Save") {
		t.Fatalf("expected Cancel + Save in inline comment edit mode; texts=%v", ttWideHover.Texts())
	}
	if _, okEdit := ttWideHover.Access("Edit comment"); okEdit {
		t.Fatalf("expected 'Edit comment' icon hidden while editing message")
	}
	_ = ttWideHover.Click("Cancel")
	ttWideHover.Frame()

	// B. Open Topbar ⋯ menu (1360x860 @2x): verifies zero duplicate "Add to Favorites"
	ttMenuLight := newShot(1360, 860, false)
	_ = ttMenuLight.Click("More actions")
	ttMenuLight.Frame()
	saveRetinaPNG(t, outDir, "03_docmenu_dedup_light.png", ttMenuLight.Image())
	fx.app.docMenuOpen = false

	// C. Narrow Note view (1024x720 @2x, sc.W=774pt < 1028pt): Callout outer-gutter badge (zero text overlap!) + hover preview card!
	ttNarrowLight := newShot(1024, 720, false)
	saveRetinaPNG(t, outDir, "04_narrow_callout_gutter_light.png", ttNarrowLight.Image())
	if pill, ok := ttNarrowLight.Access("Block comments (1)"); ok {
		ttNarrowLight.Move(pill.Bounds.X+pill.Bounds.W/2, pill.Bounds.Y+pill.Bounds.H/2)
		ttNarrowLight.Frame()
		ttNarrowLight.Frame()
		saveRetinaPNG(t, outDir, "05_narrow_hover_preview_light.png", ttNarrowLight.Image())
	}
	ttNarrowDark := newShot(1024, 720, true)
	if pill, ok := ttNarrowDark.Access("Block comments (1)"); ok {
		ttNarrowDark.Move(pill.Bounds.X+pill.Bounds.W/2, pill.Bounds.Y+pill.Bounds.H/2)
		ttNarrowDark.Frame()
		ttNarrowDark.Frame()
		saveRetinaPNG(t, outDir, "06_narrow_hover_preview_dark.png", ttNarrowDark.Image())
	}

	// D. Resolved-free Comments Drawer (1360x860 @2x, Light & Dark) — paper & gutter badges remain unobstructed!
	fx.app.OpenCommentsDrawer()
	ttDrawerLight := newShot(1360, 860, false)
	if pill, ok := ttDrawerLight.Access("Block comments (1)"); ok {
		drawerLeft := float32(1360) - CommentsDrawerW - 8
		if pill.Bounds.X+pill.Bounds.W > drawerLeft {
			t.Fatalf("expected outer-gutter comment pill to stay strictly left of Comments Drawer (right=%.1f <= %.1f)",
				pill.Bounds.X+pill.Bounds.W, drawerLeft)
		}
	}
	saveRetinaPNG(t, outDir, "07_comments_drawer_light.png", ttDrawerLight.Image())
	ttDrawerDark := newShot(1360, 860, true)
	saveRetinaPNG(t, outDir, "08_comments_drawer_dark.png", ttDrawerDark.Image())
	fx.app.CloseCommentsDrawer()

	// E. Hover-reveal Outline TOC (1360x860 @2x, Light & Dark) — moving pointer onto ≡ opens Outline without clicking!
	for _, tc := range []struct {
		dark bool
		file string
	}{
		{false, "11_outline_hover_light.png"},
		{true, "12_outline_hover_dark.png"},
	} {
		ttOutline := newShot(1360, 860, tc.dark)
		tocBtn, ok := ttOutline.Access("Outline")
		if !ok {
			t.Fatalf("expected Outline trigger in Note view (dark=%v)", tc.dark)
		}
		ttOutline.Move(tocBtn.Bounds.X+tocBtn.Bounds.W/2, tocBtn.Bounds.Y+tocBtn.Bounds.H/2)
		ttOutline.Frame()
		ttOutline.Frame()
		if !ttOutline.HasText("End-to-End Encrypted Sync") {
			t.Fatalf("expected hover-revealed Outline card to show document heading (dark=%v)", tc.dark)
		}
		saveRetinaPNG(t, outDir, tc.file, ttOutline.Image())
	}
}

func TestPageCommentWidthParityAndCommentFixesVisualAudit(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	noteJSON := []byte(`{"type":"doc","content":[` +
		`{"type":"paragraph","attrs":{"id":"blk_align_intro"},"content":[{"type":"text","text":"Reference guide linked from Welcome to Mote. Every desktop action in Mote has 1:1 parity across the CLI and Model Context Protocol."}]},` +
		`{"type":"callout","attrs":{"id":"blk_align_callout","variant":"info","emoji":"🤖"},"content":[{"type":"paragraph","content":[` +
		`{"type":"text","marks":[{"type":"bold"}],"text":"Auto-direct transport: "},` +
		`{"type":"text","text":"When Mote desktop is open, CLI & MCP commands sync over local HTTP + SSE; "},` +
		`{"type":"text","marks":[{"type":"comment","attrs":{"threadId":"th_cf_inline"}}],"text":"when closed, they fall back seamlessly to direct SQLite WAL access."}]}]},` +
		`{"type":"paragraph","attrs":{"id":"blk_align_block_cm"},"content":[{"type":"text","text":"Every synced chunk and attachment is encrypted with XChaCha20-Poly1305 and Argon2id before leaving your machine, while local SQLite remains instant and plaintext."}]}` +
		`]}`)

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "MCP & CLI Automation Guide",
		ContentJSON: noteJSON,
		Tags:        []string{"架构", "sync", "design"},
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	// 1. Page-level comment
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		ID:     "th_cf_page",
		NoteID: note.ID,
		Scope:  model.CommentScopePage,
		Author: "You",
		Body:   "你好，这是一条文档级评论，宽度应与下方正文严格一致。",
	}); err != nil {
		t.Fatalf("CreateCommentThread page: %v", err)
	}
	// 2. Inline comment inside Callout
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		ID:      "th_cf_inline",
		NoteID:  note.ID,
		Scope:   model.CommentScopeInline,
		BlockID: "blk_align_callout",
		Quote:   "SHOULD_NOT_REPEAT_IN_CARD",
		Author:  "You",
		Body:    "确认离线 WAL 回退延迟低于 5ms。",
	}); err != nil {
		t.Fatalf("CreateCommentThread inline: %v", err)
	}
	// 3. Block-level comment on the bottom paragraph
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		ID:      "th_cf_block",
		NoteID:  note.ID,
		Scope:   model.CommentScopeBlock,
		BlockID: "blk_align_block_cm",
		Author:  "You",
		Body:    "这段是针对整个 Block 的评论，悬停或选中时左侧 Block 应该高亮。",
	}); err != nil {
		t.Fatalf("CreateCommentThread block: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenNote(note.ID)

	newShot := func(dark bool) *ui.Tester {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		tt.Frame()
		return tt
	}

	ttLight := newShot(false)

	// Assert QuoteText is NOT duplicated inside the inline comment card!
	if ttLight.HasText("SHOULD_NOT_REPEAT_IN_CARD") {
		t.Fatalf("expected inline comment card NOT to duplicate QuoteText; texts=%v", ttLight.Texts())
	}

	// Assert exact 0.0pt width parity between Document Title / Page Comment row and Body Paragraph even in Wide Margin Rail mode!
	titleAcc, okTitle := ttLight.Access("Document title")
	if !okTitle {
		t.Fatalf("expected Document title in accessibility tree; accs=%+v", ttLight.AccessAll())
	}
	var introPara ui.Rect
	for _, a := range ttLight.AccessAll() {
		if a.Name == "paragraph" && a.Bounds.W > 400 {
			introPara = a.Bounds
			break
		}
	}
	if introPara.W <= 0 {
		t.Fatalf("expected intro paragraph bounds > 0; accs=%+v", ttLight.AccessAll())
	}
	if diff := titleAcc.Bounds.W - introPara.W; diff < -1.0 || diff > 1.0 {
		t.Fatalf("expected Document Title / Page Comment column width (%.1f) to match body prose width (%.1f) in margin-rail mode",
			titleAcc.Bounds.W, introPara.W)
	}
	delPageBtn, okDelPage := ttLight.Access("Delete comment")
	if !okDelPage {
		t.Fatalf("expected page comment Delete comment button; accs=%+v", ttLight.AccessAll())
	}
	// Page comment rowCard has 8pt right padding -> delete button right edge should be ~8pt inside introPara right edge (not 40pt!).
	pageRightGap := (introPara.X + introPara.W) - (delPageBtn.Bounds.X + delPageBtn.Bounds.W)
	if pageRightGap < 4 || pageRightGap > 14 {
		t.Fatalf("expected page comment row right edge aligned with prose right edge (gap=%.1fpt, want ~8pt; proseRight=%.1f, delRight=%.1f)",
			pageRightGap, introPara.X+introPara.W, delPageBtn.Bounds.X+delPageBtn.Bounds.W)
	}

	// Verify hovering the left edge of a margin comment card (inside the 32pt overlap band) works cleanly!
	blockCardAcc, okBlockCard := ttLight.Access("这段是针对整个 Block 的评论，悬停或选中时左侧 Block 应该高亮。")
	if !okBlockCard {
		t.Fatalf("expected block comment margin card visible; texts=%v", ttLight.Texts())
	}
	ttLight.Move(blockCardAcc.Bounds.X+4, blockCardAcc.Bounds.Y+8)
	ttLight.Frame()
	ttLight.Frame()
	if _, okEdit := ttLight.Access("Edit comment"); !okEdit {
		t.Fatalf("expected hovering left edge of margin comment card to reveal Edit comment; accs=%+v", ttLight.AccessAll())
	}

	outDir := strings.TrimSpace(os.Getenv("MOTE_COMMENT_FIXES_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir outDir: %v", err)
	}

	// 1. Wide Light at rest (page comment width aligned + inline comment without quote + subtle block bar at rest)
	ttRestLight := newShot(false)
	// Hover page comment row so its gray surface pill clearly shows exact right-edge alignment with prose!
	if pageBody, ok := ttRestLight.Access("你好，这是一条文档级评论，宽度应与下方正文严格一致。"); ok {
		ttRestLight.Move(pageBody.Bounds.X+20, pageBody.Bounds.Y+6)
		ttRestLight.Frame()
		ttRestLight.Frame()
	}
	saveRetinaPNG(t, outDir, "01_page_width_and_rest_light.png", ttRestLight.Image())

	// 2. Wide Light hovering the Block comment card -> target block lights up with crisp warm amber ring!
	ttHoverBlockLight := newShot(false)
	if bc, ok := ttHoverBlockLight.Access("这段是针对整个 Block 的评论，悬停或选中时左侧 Block 应该高亮。"); ok {
		ttHoverBlockLight.Move(bc.Bounds.X+20, bc.Bounds.Y+8)
		ttHoverBlockLight.Frame()
		ttHoverBlockLight.Frame()
	}
	saveRetinaPNG(t, outDir, "02_block_comment_hover_light.png", ttHoverBlockLight.Image())

	// 3. Wide Dark hovering the Block comment card!
	ttHoverBlockDark := newShot(true)
	if bc, ok := ttHoverBlockDark.Access("这段是针对整个 Block 的评论，悬停或选中时左侧 Block 应该高亮。"); ok {
		ttHoverBlockDark.Move(bc.Bounds.X+20, bc.Bounds.Y+8)
		ttHoverBlockDark.Frame()
		ttHoverBlockDark.Frame()
	}
	saveRetinaPNG(t, outDir, "03_block_comment_hover_dark.png", ttHoverBlockDark.Image())

	// 4. Comments Drawer hovering the Block comment card -> highlights target block in editor without redundant quote header!
	fx.app.OpenCommentsDrawer()
	ttDrawerHover := newShot(false)
	if bc, ok := ttDrawerHover.Access("这段是针对整个 Block 的评论，悬停或选中时左侧 Block 应该高亮。"); ok {
		ttDrawerHover.Move(bc.Bounds.X+20, bc.Bounds.Y+8)
		ttDrawerHover.Frame()
		ttDrawerHover.Frame()
	}
	saveRetinaPNG(t, outDir, "04_drawer_hover_block_light.png", ttDrawerHover.Image())
	fx.app.CloseCommentsDrawer()
}

func TestUnifiedSidebarAndEditorScrollbarVisualAudit(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Populate enough sidebar items and document blocks so BOTH Sidebar and Editor scrollbars overflow!
	for i := 0; i < 24; i++ {
		_, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   fmt.Sprintf("Workspace Note %02d", i+1),
			Content: "Sidebar overflow filler.",
			Tags:    []string{"alpha", "beta", "gamma", "delta"},
		})
		if err != nil {
			t.Fatalf("CreateNote %d: %v", i, err)
		}
	}

	var md strings.Builder
	md.WriteString("## Long Document Scrollbar Parity\n\n")
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&md, "Paragraph %02d verifying unified translucent scrollbar styling, edge clearance, and bottom-right corner insets across Sidebar and Editor.\n\n", i+1)
	}
	longNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Long Scrollbar Parity Spec",
		Content: md.String(),
		Tags:    []string{"design", "scroll"},
	})
	if err != nil {
		t.Fatalf("CreateNote longNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	fx.app.OpenNote(longNote.ID)

	// Verify MainView installs Mote's unified translucent ScrollbarStyle onto ui.Context.Theme().
	var capturedThemeStyle ui.ScrollbarStyle
	ttCheck := ui.NewTesterWith(func(c *ui.Context) {
		fx.app.MainView(c)
		capturedThemeStyle = c.Theme().ScrollbarStyle
	}, 1280, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttCheck.Frame()
	if capturedThemeStyle.ThumbWidth != design.ScrollThumb || capturedThemeStyle.Thumb.A == 0 || capturedThemeStyle.Thumb.A == 255 {
		t.Fatalf("expected MainView to install unified translucent ScrollbarStyle (ThumbWidth=%.1f), got %+v",
			design.ScrollThumb, capturedThemeStyle)
	}

	outDir := strings.TrimSpace(os.Getenv("MOTE_SCROLLBAR_VERIFY_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir outDir: %v", err)
	}

	renderPair := func(prefix string, mat theme.SurfacePreset, dark bool) {
		fx.app.SetSurfaceMaterial(mat)
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, 1280, 720, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		// Hover over Sidebar scroll area -> reveal Sidebar scrollbar
		tt.Move(120, 320)
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, prefix+"_sidebar.png", tt.Image())
		// Hover over Editor scroll area -> reveal Editor scrollbar
		tt.Move(760, 320)
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, prefix+"_editor.png", tt.Image())
	}

	renderPair("01_glass_light", theme.SurfaceGlass, false)
	renderPair("02_glass_dark", theme.SurfaceGlass, true)
}

func TestTagDeletionUndoAndSidebarFolderClickToggle(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Seed a folder with a child note + workspace tags + a Collection with multi_select options.
	folder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "工作目录"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	fid := folder.ID
	n1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "架构方案",
		FolderID: &fid,
		Tags:     []string{"alpha", "beta", "gamma"},
	})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "设计原则",
		Tags:  []string{"alpha"},
	}); err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}

	// Collection with a multi_select "Tags" property for testing option deletion inside cell popover.
	dbRec, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Tasks"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	tagPropCfg := json.RawMessage(`{"options":{"opt_draft":{"id":"opt_draft","label":"Draft","color":"amber","order":"a0"},"opt_live":{"id":"opt_live","label":"Live","color":"emerald","order":"a1"}}}`)
	tagProp, err := fx.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbRec.ID,
		Name:       "Labels",
		Type:       "multi_select",
		ConfigJSON: tagPropCfg,
	})
	if err != nil {
		t.Fatalf("CreateProperty: %v", err)
	}
	rowNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Task One",
		DatabaseID: &dbRec.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote row: %v", err)
	}
	initVal := `["opt_draft"]`
	if _, err := fx.ops.SetNotePropertyValue(ctx, rowNote.ID, tagProp.ID, noteops.SetPropertyValueInput{
		ValueType: "multi_select",
		ValueJSON: &initVal,
	}); err != nil {
		t.Fatalf("SetNotePropertyValue: %v", err)
	}

	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Ensure folder starts collapsed in sidebar.
	fx.app.folderOpen[folder.ID] = false
	fx.app.OpenHome()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.SetScale(2.0)
	tt.Frame()
	tt.Frame()

	// --- Issue 2: Clicking sidebar folder opens+expands it; clicking again directly collapses it! ---
	if fx.app.folderOpen[folder.ID] {
		t.Fatalf("expected folder to start collapsed")
	}
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("first click on sidebar folder failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := fx.app.CurrentTarget(); got.Kind != state.NavFolder || got.ID != folder.ID {
		t.Fatalf("expected NavFolder(%s), got %+v", folder.ID, got)
	}
	if !fx.app.folderOpen[folder.ID] {
		t.Fatalf("expected folder to expand after first click")
	}
	// Click the folder row again directly (NOT the chevron!) -> must collapse immediately!
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("second click on active sidebar folder failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.folderOpen[folder.ID] {
		t.Fatalf("expected second click on active sidebar folder to collapse it directly")
	}
	// Click a third time -> re-expands!
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("third click on active sidebar folder failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !fx.app.folderOpen[folder.ID] {
		t.Fatalf("expected third click on active sidebar folder to expand it again")
	}

	// --- Issue 1A: Delete tag directly from # Tags Index view + 1-click ToastUndo ---
	fx.app.OpenTags()
	tt.Frame()
	tt.Frame()

	if outDir := strings.TrimSpace(os.Getenv("MOTE_TAG_FOLDER_FIX_VERIFY_DIR")); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		saveRetinaPNG(t, outDir, "01_tags_index_light.png", tt.Image())
		fx.app.SetThemeMode(contracts.ThemeDark)
		ttDark := ui.NewTesterWith(fx.app.MainView, 1280, 760, ui.TesterOptions{
			Dark:        true,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		ttDark.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		ttDark.SetScale(2.0)
		ttDark.Frame()
		ttDark.Frame()
		saveRetinaPNG(t, outDir, "02_tags_index_dark.png", ttDark.Image())

		fx.app.OpenTag("beta")
		ttDark.Frame()
		ttDark.Frame()
		saveRetinaPNG(t, outDir, "04_tag_browse_dark.png", ttDark.Image())

		fx.app.SetThemeMode(contracts.ThemeLight)
		theme.SetDark(false)
		fx.app.OpenTag("beta")
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, "03_tag_browse_light.png", tt.Image())

		fx.app.OpenTags()
		tt.Frame()
		tt.Frame()
	}

	if err := tt.Click("Delete #alpha"); err != nil {
		t.Fatalf("Click Delete #alpha failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if slices.Contains(tt.Texts(), "#alpha") || slices.Contains(tt.Texts(), "Delete #alpha") {
		t.Fatalf("expected #alpha pill removed from Tags index; texts=%v", tt.Texts())
	}
	if !tt.HasText("Deleted #alpha") {
		t.Fatalf("expected Deleted #alpha undo toast; texts=%v", tt.Texts())
	}
	gotNote, _ := fx.ops.GetNote(ctx, n1.ID)
	for _, tg := range gotNote.Tags {
		if tg == "alpha" {
			t.Fatalf("expected alpha stripped from note %s, tags=%v", n1.ID, gotNote.Tags)
		}
	}
	// Undo restores #alpha onto all affected notes!
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("Click Undo after Delete #alpha failed: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if !slices.Contains(tt.Texts(), "#alpha") {
		t.Fatalf("expected Undo to restore #alpha in Tags index; texts=%v", tt.Texts())
	}

	// --- Issue 1B: Delete tag directly from single #tag view -> returns to NavTags with Undo ---
	fx.app.OpenTag("beta")
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Delete tag"); err != nil {
		t.Fatalf("Click Delete tag in NavTag view failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := fx.app.CurrentTarget(); got.Kind != state.NavTags {
		t.Fatalf("expected NavTags after deleting active tag, got %+v", got)
	}
	if slices.Contains(tt.Texts(), "#beta") || slices.Contains(tt.Texts(), "Delete #beta") {
		t.Fatalf("expected #beta removed from Tags index; texts=%v", tt.Texts())
	}

	// --- Issue 1C: Delete option directly inside Collection Multi-select cell popover + Undo ---
	fx.app.OpenCollection(dbRec.ID)
	tt.Frame()
	tt.Frame()
	cs := fx.app.colState()
	cs.multiSelectRow = rowNote.ID
	cs.multiSelectProp = tagProp.ID
	cs.multiSelectDBID = dbRec.ID
	cs.multiSelectRect = ui.Rect{X: 400, Y: 200, W: 160, H: 36}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Delete option: Draft"); err != nil {
		t.Fatalf("Click Delete option: Draft in multi-select popover failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if slices.Contains(tt.Texts(), "Toggle option: Draft") || slices.Contains(tt.Texts(), "Delete option: Draft") {
		t.Fatalf("expected Draft option deleted from multi-select popover; texts=%v", tt.Texts())
	}
	if !tt.HasText("Deleted Draft") {
		t.Fatalf("expected Deleted Draft undo toast; texts=%v", tt.Texts())
	}
}
