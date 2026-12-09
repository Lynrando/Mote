package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

func writeQuickNotePreviewPNG(t *testing.T, dir, name string, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: nil screenshot image", name)
	}
	if img.Bounds().Dx() != 1120 || img.Bounds().Dy() != 960 {
		t.Fatalf("%s: expected 2x Retina 1120x960 screenshot, got %dx%d", name, img.Bounds().Dx(), img.Bounds().Dy())
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dir, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode(%s): %v", name, err)
	}
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", dst, err)
	}
}

func TestQuickNoteVisualRenderAndRetinaPreviews(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	engFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"})
	if err != nil {
		t.Fatalf("CreateFolder Engineering: %v", err)
	}
	if _, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Design System", ParentID: &engFolder.ID}); err != nil {
		t.Fatalf("CreateFolder Design System: %v", err)
	}
	if _, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Product Roadmap"}); err != nil {
		t.Fatalf("CreateDatabase Product Roadmap: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	const previewDir = "/tmp/mote_qn_verify"
	newQNTester := func(dark bool, surface theme.SurfacePreset) *ui.Tester {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		fx.app.SetSurfaceMaterial(surface)
		tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 68, Bottom: 30})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 1. Fresh empty scratchpad in Apple Glass Light
	ttEmpty := newQNTester(false, theme.SurfaceGlass)
	if !ttEmpty.HasText("Workspace") || !ttEmpty.HasText("0 words · 0 chars") || !ttEmpty.HasText("Save & New") || !ttEmpty.HasText("Save") {
		t.Fatalf("expected calm empty Quick Note chrome, texts=%v", ttEmpty.Texts())
	}
	if ttEmpty.HasText("⌘↵ Save  ·  Esc Close") || strings.Contains(strings.Join(ttEmpty.Texts(), " "), "⌘↵ Save") {
		t.Fatalf("empty Quick Note footer must NOT repeat duplicate '⌘↵ Save' hint on the left, texts=%v", ttEmpty.Texts())
	}
	if err := ttEmpty.Click("Close"); err == nil {
		t.Fatal("Quick Note topbar must NOT render a redundant custom × Close button")
	}
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_empty_light.png", ttEmpty.Image())

	// Populate rich formatted note content + destination + inline tags
	fx.app.qnTitle = "Quick Capture Redesign Notes"
	fx.app.qnDestKind = qnDestFolder
	fx.app.qnDestID = engFolder.ID
	fx.app.qnTags = []string{"design", "apple-glass", "v1.2"}
	fx.app.setQuickNoteBodyMarkdown(strings.Join([]string{
		"Capture thoughts with **zero visual friction** and `⌘↵` instant save.",
		"",
		"- [x] Frameless 22pt bold title with Enter/↓ flow into body",
		"- [ ] Inline `#tag` chips & borderless `+ Tag` trigger",
		"- [ ] Destination pill for **Home**, Folders, or Collections",
	}, "\n"))

	// 2. Apple Glass Light (2x Retina)
	ttGlassLight := newQNTester(false, theme.SurfaceGlass)
	if !ttGlassLight.HasText("Engineering") || !ttGlassLight.HasText("#design") || !ttGlassLight.HasText("#apple-glass") {
		t.Fatalf("expected Engineering destination and inline tags in Glass Light, texts=%v", ttGlassLight.Texts())
	}
	if !strings.Contains(strings.Join(ttGlassLight.Texts(), " "), "words") {
		t.Fatalf("expected live word count metadata in footer, texts=%v", ttGlassLight.Texts())
	}
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_light.png", ttGlassLight.Image())

	// 3. Apple Glass Dark (2x Retina)
	ttGlassDark := newQNTester(true, theme.SurfaceGlass)
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_dark.png", ttGlassDark.Image())

	// 4. Crafted Minimal Light (2x Retina)
	ttMinLight := newQNTester(false, theme.SurfaceMinimal)
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_minimal_light.png", ttMinLight.Image())

	// 5. Crafted Minimal Dark (2x Retina)
	ttMinDark := newQNTester(true, theme.SurfaceMinimal)
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_minimal_dark.png", ttMinDark.Image())

	// 6. Destination Popover open in Apple Glass Light
	ttPop := newQNTester(false, theme.SurfaceGlass)
	if err := ttPop.Click("Destination: Engineering"); err != nil {
		t.Fatalf("click destination pill: %v", err)
	}
	ttPop.Frame()
	ttPop.Frame()
	if !ttPop.HasText("Workspace") || !ttPop.HasText("Folders") || !ttPop.HasText("Collections") || !ttPop.HasText("Product Roadmap") {
		t.Fatalf("expected destination popover sections and items, texts=%v", ttPop.Texts())
	}
	writeQuickNotePreviewPNG(t, previewDir, "quick_note_dest_popover_light.png", ttPop.Image())
}

func TestQuickNoteAutoFocusKeyboardFlowAndCmdEnterSave(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	closed := false
	fx.app.SetQuickNoteCloser(func() { closed = true })

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Auto-focused directly inside the rich BlockEditor body on open:
	// typing "- [ ] " converts block 0 into a live taskList checklist item!
	tt.Type("- [ ] Review floating glass polish")
	tt.Frame()

	// Verify live metadata updated in footer.
	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "4 words") {
		t.Fatalf("expected live word count for typed body, texts=%v", tt.Texts())
	}

	// Pressing Up at start of body jumps smoothly into the borderless Title input.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()
	tt.Type("Launch Checklist")
	tt.Frame()
	if fx.app.qnTitle != "Launch Checklist" {
		t.Fatalf("expected Up from doc start to focus Title input, got qnTitle=%q", fx.app.qnTitle)
	}

	// Pressing Enter in Title jumps smoothly back into the BlockEditor body.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("Ship with zero boxy borders.")
	tt.Frame()

	// Pressing ⌘↵ saves rich ContentJSON to SQLite, syncs AppState live, and closes Quick Note.
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()

	if !closed {
		t.Fatal("expected ⌘↵ to close Quick Note window")
	}

	// Verify live AppState sync (main window sees the note immediately without manual reload).
	snap := fx.st.Snapshot()
	var foundID string
	for _, n := range snap.Notes {
		if n.Title == "Launch Checklist" {
			foundID = n.ID
			break
		}
	}
	if foundID == "" {
		t.Fatalf("expected newly saved Quick Note in live AppState snapshot, notes=%+v", snap.Notes)
	}

	saved, err := fx.ops.GetNote(ctx, foundID)
	if err != nil || saved == nil {
		t.Fatalf("GetNote(%s): %v", foundID, err)
	}
	rawJSON := string(saved.ContentJSON)
	if !strings.Contains(rawJSON, `"taskList"`) || !strings.Contains(rawJSON, "Review floating glass polish") || !strings.Contains(rawJSON, "Ship with zero boxy borders.") {
		t.Fatalf("expected rich taskList ContentJSON persisted in SQLite, got %s", rawJSON)
	}
	var parsed map[string]any
	if err := json.Unmarshal(saved.ContentJSON, &parsed); err != nil || parsed["type"] != "doc" {
		t.Fatalf("expected valid Tiptap doc JSON, got err=%v raw=%s", err, rawJSON)
	}
}

func TestQuickNoteTagsDestinationsAndSaveAndNew(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	rootFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("CreateFolder Projects: %v", err)
	}
	subFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Mote", ParentID: &rootFolder.ID})
	if err != nil {
		t.Fatalf("CreateFolder Mote: %v", err)
	}
	colDB, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Reading List"})
	if err != nil {
		t.Fatalf("CreateDatabase Reading List: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	closeCount := 0
	fx.app.SetQuickNoteCloser(func() { closeCount++ })

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Add multiple inline tags via + Tag trigger (comma-separated instant commit + Enter commit),
	// and verify Esc dismisses an active tag draft without closing Quick Note.
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("click Add tag: %v", err)
	}
	tt.Frame()
	tt.Type("design, fleeting")
	tt.Frame()
	if !tt.HasText("#design") || !tt.HasText("#fleeting") {
		t.Fatalf("expected #design and #fleeting chips, texts=%v", tt.Texts())
	}

	// Typing an uncommitted draft and pressing Esc must cancel only the tag editor (NOT close Quick Note).
	tt.Type("discard-me")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if closeCount != 0 || fx.app.qnTagEditing || tt.HasText("#discard-me") {
		t.Fatalf("expected Esc to close tag editor and discard draft only, closeCount=%d editing=%v tags=%v",
			closeCount, fx.app.qnTagEditing, fx.app.qnTags)
	}

	// Re-open tag editor, commit a single tag via Enter, then press Enter on empty draft to collapse cleanly.
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("click Add tag second time: %v", err)
	}
	tt.Frame()
	tt.Type("temp")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("#temp") {
		t.Fatalf("expected #temp chip after Enter, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.qnTagEditing || closeCount != 0 {
		t.Fatalf("expected empty Enter to collapse tag input without closing, editing=%v closeCount=%d",
			fx.app.qnTagEditing, closeCount)
	}

	// Remove #fleeting and #temp via their × buttons.
	if err := tt.Click("Remove #fleeting"); err != nil {
		t.Fatalf("click Remove #fleeting: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Remove #temp"); err != nil {
		t.Fatalf("click Remove #temp: %v", err)
	}
	tt.Frame()
	if tt.HasText("#fleeting") || tt.HasText("#temp") || !tt.HasText("#design") {
		t.Fatalf("expected #fleeting/#temp removed and #design retained, tags=%v", fx.app.qnTags)
	}

	// 2. Open Destination popover, verify Esc closes only popover, then choose nested folder "Projects / Mote".
	if err := tt.Click("Destination: Workspace"); err != nil {
		t.Fatalf("click Destination Workspace: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Projects / Mote") || !tt.HasText("Reading List") {
		t.Fatalf("expected folder and collection options in destination popover, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if closeCount != 0 || fx.app.qnDestMenuOpen {
		t.Fatalf("expected Esc to close destination popover only, closeCount=%d open=%v", closeCount, fx.app.qnDestMenuOpen)
	}

	if err := tt.Click("Destination: Workspace"); err != nil {
		t.Fatalf("re-open Destination popover: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Projects / Mote"); err != nil {
		t.Fatalf("select folder destination: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Mote") {
		t.Fatalf("expected Destination pill updated to Mote, texts=%v", tt.Texts())
	}

	// Fill note and click "Save & New".
	fx.app.qnTitle = "Folder Captured Note"
	fx.app.setQuickNoteBodyMarkdown("Saved straight into **Projects / Mote**.")
	tt.Frame()
	if err := tt.Click("Save & New"); err != nil {
		t.Fatalf("click Save & New: %v", err)
	}
	tt.Frame()

	if closeCount != 0 {
		t.Fatalf("Save & New must keep Quick Note open, closeCount=%d", closeCount)
	}
	if fx.app.qnTitle != "" || len(fx.app.qnTags) != 0 {
		t.Fatalf("expected draft reset after Save & New, title=%q tags=%v", fx.app.qnTitle, fx.app.qnTags)
	}
	// Verify folder note persisted in SQLite with exact FolderID and Tag.
	var folderNoteID string
	for _, n := range fx.st.Snapshot().Notes {
		if n.Title == "Folder Captured Note" {
			folderNoteID = n.ID
			break
		}
	}
	if folderNoteID == "" {
		t.Fatal("expected Folder Captured Note in live AppState snapshot after Save & New")
	}
	folderNote, err := fx.ops.GetNote(ctx, folderNoteID)
	if err != nil || folderNote == nil {
		t.Fatalf("GetNote folderNote: %v", err)
	}
	if folderNote.FolderID == nil || *folderNote.FolderID != subFolder.ID {
		t.Fatalf("expected FolderID=%q, got %v", subFolder.ID, folderNote.FolderID)
	}
	if folderNote.DatabaseID != nil {
		t.Fatalf("expected nil DatabaseID for folder note, got %v", *folderNote.DatabaseID)
	}
	if len(folderNote.Tags) != 1 || folderNote.Tags[0] != "design" {
		t.Fatalf("expected tags=[design], got %v", folderNote.Tags)
	}

	// 3. Switch destination to Collection "Reading List" and save via ⌘↵.
	if err := tt.Click("Destination: Mote"); err != nil {
		t.Fatalf("open Destination popover from Mote: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Reading List"); err != nil {
		t.Fatalf("select Collection Reading List: %v", err)
	}
	tt.Frame()

	fx.app.qnTitle = "Designing Data-Intensive Applications"
	fx.app.setQuickNoteBodyMarkdown("Chapter 5 replication notes.")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()

	if closeCount != 1 {
		t.Fatalf("expected ⌘↵ to close Quick Note once, closeCount=%d", closeCount)
	}

	var colNoteID string
	for _, n := range fx.st.Snapshot().Notes {
		if n.Title == "Designing Data-Intensive Applications" {
			colNoteID = n.ID
			break
		}
	}
	if colNoteID == "" {
		t.Fatal("expected Collection note in live AppState snapshot")
	}
	colNote, err := fx.ops.GetNote(ctx, colNoteID)
	if err != nil || colNote == nil {
		t.Fatalf("GetNote colNote: %v", err)
	}
	if colNote.DatabaseID == nil || *colNote.DatabaseID != colDB.ID {
		t.Fatalf("expected DatabaseID=%q, got %v", colDB.ID, colNote.DatabaseID)
	}
	if colNote.FolderID != nil {
		t.Fatalf("expected nil FolderID for collection note, got %v", *colNote.FolderID)
	}
}

func TestQuickNotePinToDesktopHookAndFallback(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	closed := false
	fx.app.SetQuickNoteCloser(func() { closed = true })

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Without onPinNoteToDesktop wired, Pin to desktop is hidden (never overloaded as Favorite)
	// and clicking the star "Add to Favorites" toggles qnPinned and persists Pinned=true on save.
	if _, hasPin := tt.Find("Pin to desktop"); hasPin {
		t.Fatal("expected Pin to desktop hidden when no desktop pin hook is wired")
	}
	if err := tt.Click("Add to Favorites"); err != nil {
		t.Fatalf("click Add to Favorites (toggle): %v", err)
	}
	tt.Frame()
	if !fx.app.qnPinned {
		t.Fatal("expected qnPinned=true after clicking Add to Favorites")
	}
	fx.app.qnTitle = "Pinned Thought"
	fx.app.setQuickNoteBodyMarkdown("Keep this pinned in Mote.")
	tt.Frame()
	if err := tt.Click("Save & New"); err != nil {
		t.Fatalf("click Save & New: %v", err)
	}
	tt.Frame()

	var pinnedNoteID string
	for _, n := range fx.st.Snapshot().Notes {
		if n.Title == "Pinned Thought" {
			pinnedNoteID = n.ID
			break
		}
	}
	if pinnedNoteID == "" {
		t.Fatal("expected Pinned Thought saved")
	}
	pinnedDetail, err := fx.ops.GetNote(ctx, pinnedNoteID)
	if err != nil || !bool(pinnedDetail.Pinned) {
		t.Fatalf("expected Pinned=true on saved note, err=%v pinned=%v", err, pinnedDetail.Pinned)
	}

	// 2. With onPinNoteToDesktop wired (Ticket #42 integration), clicking Pin saves, closes, and invokes callback.
	var desktopPinnedID string
	fx.app.SetOnPinNoteToDesktop(func(noteID string) {
		desktopPinnedID = noteID
	})
	fx.app.qnTitle = "Float On Desktop"
	fx.app.setQuickNoteBodyMarkdown("Always visible scratchpad.")
	tt.Frame()
	if err := tt.Click("Pin to desktop"); err != nil {
		t.Fatalf("click Pin to desktop (hook): %v", err)
	}
	tt.Frame()

	if !closed {
		t.Fatal("expected Quick Note to close after Save & Pin to desktop")
	}
	if desktopPinnedID == "" {
		t.Fatal("expected onPinNoteToDesktop callback to receive created note ID")
	}
	floated, err := fx.ops.GetNote(ctx, desktopPinnedID)
	if err != nil || floated == nil || floated.Title != "Float On Desktop" {
		t.Fatalf("expected persisted note for desktop pin hook, err=%v note=%+v", err, floated)
	}
}

func TestQuickNoteCmdSSaveLayersIconDefaultDBFilterAndNoCustomClose(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	namedCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Project Tracker"})
	if err != nil {
		t.Fatalf("CreateDatabase Project Tracker: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	// 1. Verify collectQuickNoteCollections & resolveQuickNoteDestination exclude unnamed DefaultDatabaseID
	// and use the consistent "layers" icon for Collections.
	snap := fx.st.Snapshot()
	snapWithDefault := snap
	snapWithDefault.Databases = append([]model.Database{
		{ID: model.DefaultDatabaseID, Name: ""},
	}, snap.Databases...)

	cols := collectQuickNoteCollections(snapWithDefault)
	foundNamed := false
	for _, db := range cols {
		if db.ID == model.DefaultDatabaseID && strings.TrimSpace(db.Name) == "" {
			t.Fatalf("collectQuickNoteCollections must filter out unnamed DefaultDatabaseID, got %+v", cols)
		}
		if db.ID == namedCol.ID {
			foundNamed = true
		}
	}
	if !foundNamed {
		t.Fatalf("expected named Collection %q in Quick Note destinations, got %+v", namedCol.Name, cols)
	}

	fx.app.qnDestKind = qnDestCollection
	fx.app.qnDestID = model.DefaultDatabaseID
	if info := fx.app.resolveQuickNoteDestination(snapWithDefault); info.kind != qnDestHome {
		t.Fatalf("expected unnamed DefaultDatabaseID to fall back to Home, got %+v", info)
	}

	fx.app.qnDestKind = qnDestCollection
	fx.app.qnDestID = namedCol.ID
	destInfo := fx.app.resolveQuickNoteDestination(snapWithDefault)
	if destInfo.kind != qnDestCollection || destInfo.icon != "layers" || destInfo.label != "Project Tracker" {
		t.Fatalf("expected Collection destination with icon='layers', got %+v", destInfo)
	}
	fx.app.qnDestKind = qnDestHome
	fx.app.qnDestID = ""

	closeCount := 0
	fx.app.SetQuickNoteCloser(func() { closeCount++ })

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// 2. No custom topbar × close button, and no duplicate "⌘↵ Save" hint on left footer.
	if err := tt.Click("Close"); err == nil {
		t.Fatal("Quick Note topbar must not render a custom × close button")
	}
	if strings.Contains(strings.Join(tt.Texts(), " "), "⌘↵ Save") {
		t.Fatalf("Quick Note footer must not contain duplicate '⌘↵ Save' hint, texts=%v", tt.Texts())
	}

	// 3. ⌘S saves & closes Quick Note when body editor is focused.
	tt.Type("Captured via Cmd+S from body")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if closeCount != 1 {
		t.Fatalf("expected ⌘S from body editor to save and close Quick Note, closeCount=%d", closeCount)
	}
	foundBodyNote := false
	for _, n := range fx.st.Snapshot().Notes {
		if strings.Contains(n.Excerpt, "Captured via Cmd+S from body") {
			foundBodyNote = true
			break
		}
	}
	if !foundBodyNote {
		t.Fatalf("expected note saved via ⌘S from body in snapshot, notes=%+v", fx.st.Snapshot().Notes)
	}

	// 4. ⌘S saves & closes Quick Note when title input is focused.
	// Clear the previous save toast so the top-center toast does not sit over the title input.
	fx.app.toaster.DismissFront()
	fx.app.PrepareQuickNoteForOpen()
	tt.Frame()
	tt.Frame()
	// Jump from body start up into Title via KeyUp (testing both keyboard flow and title ⌘S).
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()
	tt.Type("Saved From Title CmdS")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if closeCount != 2 {
		t.Fatalf("expected ⌘S from title input to save and close Quick Note, closeCount=%d", closeCount)
	}
	foundTitleNote := false
	for _, n := range fx.st.Snapshot().Notes {
		if n.Title == "Saved From Title CmdS" {
			foundTitleNote = true
			break
		}
	}
	if !foundTitleNote {
		t.Fatalf("expected note saved via ⌘S from title in snapshot, notes=%+v", fx.st.Snapshot().Notes)
	}

	// 5. ⌘S saves & closes Quick Note when inline Tag editor is focused (committing pending tag draft).
	fx.app.PrepareQuickNoteForOpen()
	fx.app.qnTitle = "Saved From Tag CmdS"
	tt.Frame()
	if err := tt.Click("Add tag"); err != nil {
		t.Fatalf("click Add tag: %v", err)
	}
	tt.Frame()
	tt.Type("quicktag")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if closeCount != 3 {
		t.Fatalf("expected ⌘S from inline tag input to save and close Quick Note, closeCount=%d", closeCount)
	}
	var tagNoteID string
	for _, n := range fx.st.Snapshot().Notes {
		if n.Title == "Saved From Tag CmdS" {
			tagNoteID = n.ID
			break
		}
	}
	if tagNoteID == "" {
		t.Fatal("expected note saved via ⌘S from tag input in snapshot")
	}
	tagDetail, err := fx.ops.GetNote(ctx, tagNoteID)
	if err != nil || tagDetail == nil || len(tagDetail.Tags) != 1 || tagDetail.Tags[0] != "quicktag" {
		t.Fatalf("expected pending tag committed on ⌘S, got %+v err=%v", tagDetail, err)
	}
}
