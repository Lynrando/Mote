package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

type emptyWorkspaceFixture struct {
	app     *App
	st      *state.AppState
	ops     *noteops.Service
	blobSvc *blob.Service
	cleanup func()
}

func newEmptyWorkspaceFixture(t *testing.T) *emptyWorkspaceFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	localStore, err := local.New(dir)
	if err != nil {
		_ = dbStore.Close()
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(dir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	settings := config.NewDesktopSettingsStore(cfg)

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	if err := st.Refresh(ctx); err != nil {
		_ = dbStore.Close()
		t.Fatalf("st.Refresh: %v", err)
	}
	app := NewApp(st)

	return &emptyWorkspaceFixture{
		app:     app,
		st:      st,
		ops:     ops,
		blobSvc: blobSvc,
		cleanup: func() {
			app.Close()
			st.Close()
			_ = dbStore.Close()
		},
	}
}

func TestExternalMDOpenEditDiskRoundTripZeroDBWritesAndSaveToMoteWithImage(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a real external Markdown file with frontmatter, checklist, code block, and a local relative PNG image.
	extDir := t.TempDir()
	assetsDir := filepath.Join(extDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll assets: %v", err)
	}
	imgBytes := makeSamplePNG(t, 48, 32, color.RGBA{R: 34, G: 139, B: 230, A: 255})
	imgSum := sha256.Sum256(imgBytes)
	imgSHA := hex.EncodeToString(imgSum[:])
	if err := os.WriteFile(filepath.Join(assetsDir, "diagram.png"), imgBytes, 0o644); err != nil {
		t.Fatalf("WriteFile diagram.png: %v", err)
	}

	mdPath := filepath.Join(extDir, "architecture.md")
	initialMD := strings.Join([]string{
		"---",
		"author: Lynran",
		"tags: [design, local]",
		"---",
		"",
		"# System Architecture",
		"",
		"Initial body text for external editing.",
		"",
		"![System Diagram](assets/diagram.png)",
		"",
		"- [x] Local disk round-trip",
		"- [ ] Archive into Mote",
		"",
	}, "\n")
	if err := os.WriteFile(mdPath, []byte(initialMD), 0o644); err != nil {
		t.Fatalf("WriteFile architecture.md: %v", err)
	}

	var openedInMainID string
	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{
		OpenNoteInMainWindow: func(noteID string) {
			openedInMainID = noteID
			fx.app.FocusPinnedNoteInMain(noteID)
		},
	})
	defer sess.Close()

	// 1. Opening an external .md file MUST NOT write ANY note or blob into Mote's SQLite workspace!
	listRes, err := fx.ops.ListNotes(ctx, noteops.ListNotesInput{})
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	if len(listRes.Notes) != 0 {
		t.Fatalf("opening external .md must not create SQLite notes, got %d", len(listRes.Notes))
	}
	if _, err := fx.blobSvc.GetMetadata(ctx, imgSHA); err == nil {
		t.Fatal("opening external .md must not upload local relative images into CAS/SQLite yet")
	}

	// Verify in-memory image preview decodes asynchronously without blocking UI or touching CAS!
	deadline := time.Now().Add(2 * time.Second)
	var previewBmp *ui.Bitmap
	for time.Now().Before(deadline) {
		bmp, known := sess.getLocalImageBitmap(imgSHA, 400)
		if !known {
			t.Fatal("expected local relative PNG image to be registered as a known local image")
		}
		if bmp != nil {
			previewBmp = bmp
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if previewBmp == nil {
		t.Fatal("expected local relative PNG image to decode asynchronously into in-memory preview bitmap")
	}
	if got := sess.DisplayTitle(); got != "System Architecture" {
		t.Fatalf("DisplayTitle() = %q, want %q", got, "System Architecture")
	}

	tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("architecture.md") || !tt.HasText("Save to Mote") {
		t.Fatalf("expected filename and Save to Mote button in topbar, texts=%v", tt.Texts())
	}
	if sess.IsDirty() {
		t.Fatal("expected clean session right after initial disk load")
	}

	// 2. Edit content in the standalone BlockEditor -> dirty becomes true, Unsaved badge shows, ⌘S writes back to disk!
	sess.Editor().Focus()
	tt.Frame()
	tt.Key(0, ui.KeyDown) // navigate from leading H1 into body paragraph block
	tt.Frame()
	tt.Type("Edited inline. ")
	tt.Frame()

	if !sess.IsDirty() {
		t.Fatal("expected sess.IsDirty() == true after editing content")
	}
	if !tt.HasText("Unsaved") {
		t.Fatalf("expected Unsaved indicator in topbar while dirty, texts=%v", tt.Texts())
	}

	// Press ⌘S to save atomically back to the exact original disk file.
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()

	if sess.IsDirty() {
		t.Fatal("expected sess.IsDirty() == false immediately after ⌘S")
	}
	if !tt.HasText("Saved") {
		t.Fatalf("expected unified 'Saved' toast after ⌘S, texts=%v", tt.Texts())
	}

	diskAfterBytes, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("ReadFile after ⌘S: %v", err)
	}
	diskAfter := string(diskAfterBytes)
	if !strings.Contains(diskAfter, "author: Lynran") {
		t.Fatalf("expected YAML frontmatter preserved verbatim on disk, got:\n%s", diskAfter)
	}
	if !strings.Contains(diskAfter, "# System Architecture") {
		t.Fatalf("expected leading H1 preserved cleanly without loss, got:\n%s", diskAfter)
	}
	if strings.Count(diskAfter, "# System Architecture") != 1 {
		t.Fatalf("expected leading H1 not duplicated, got:\n%s", diskAfter)
	}
	if !strings.Contains(diskAfter, "Edited inline.") {
		t.Fatalf("expected edited content written to disk, got:\n%s", diskAfter)
	}
	if !strings.Contains(diskAfter, "![System Diagram](assets/diagram.png)") {
		t.Fatalf("expected relative image target preserved losslessly on disk, got:\n%s", diskAfter)
	}

	// SQLite MUST STILL have 0 notes and 0 blobs after editing and saving to disk!
	listRes, err = fx.ops.ListNotes(ctx, noteops.ListNotesInput{})
	if err != nil {
		t.Fatalf("ListNotes after disk save: %v", err)
	}
	if len(listRes.Notes) != 0 {
		t.Fatalf("saving to disk must not write any notes to SQLite, got %d", len(listRes.Notes))
	}
	if _, err := fx.blobSvc.GetMetadata(ctx, imgSHA); err == nil {
		t.Fatal("saving to disk must not upload blobs into Mote CAS")
	}

	// 3. Click "Save to Mote" -> imports note + uploads relative PNG into blob.Service + updates AppState + exposes Open button!
	if err := tt.Click("Save to Mote"); err != nil {
		t.Fatalf("click Save to Mote: %v", err)
	}
	tt.Frame()
	tt.Frame()

	importedID := sess.ImportedNoteID()
	if importedID == "" {
		t.Fatal("expected ImportedNoteID populated after clicking Save to Mote")
	}
	if !tt.HasText("Saved in Mote · Open") {
		t.Fatalf("expected topbar CTA replaced with 'Saved in Mote · Open', texts=%v", tt.Texts())
	}

	// Verify note persisted in SQLite with extracted title, tags, body, and uploaded CAS image!
	importedNote, err := fx.ops.GetNote(ctx, importedID)
	if err != nil || importedNote == nil {
		t.Fatalf("GetNote imported: %v", err)
	}
	if importedNote.Title != "System Architecture" {
		t.Fatalf("imported Note.Title = %q, want %q", importedNote.Title, "System Architecture")
	}
	if importedNote.FolderID != nil {
		t.Fatalf("direct Save to Mote expected Home (FolderID == nil), got %q", *importedNote.FolderID)
	}
	if !strings.Contains(importedNote.PlainText, "Edited inline.") {
		t.Fatalf("expected imported note to contain edited body text, got %q", importedNote.PlainText)
	}
	if !slices.Contains(importedNote.Tags, "design") || !slices.Contains(importedNote.Tags, "local") {
		t.Fatalf("expected frontmatter tags imported, got %v", importedNote.Tags)
	}

	// Verify local relative PNG was uploaded into blob.Service and bound into the note's moteImage AST!
	meta, err := fx.blobSvc.GetMetadata(ctx, imgSHA)
	if err != nil || meta == nil {
		t.Fatalf("expected local relative PNG uploaded to blob.Service (sha=%s), err=%v", imgSHA, err)
	}
	if importedNote.CoverBlobHash != imgSHA {
		t.Fatalf("imported Note.CoverBlobHash = %q, want %q", importedNote.CoverBlobHash, imgSHA)
	}
	_, _, _, blobHashes := tiptap.ExtractProjection(importedNote.ContentJSON)
	if !slices.Contains(blobHashes, imgSHA) {
		t.Fatalf("expected moteImage blob hash %s in imported ContentJSON, got %v", imgSHA, blobHashes)
	}

	// Verify AppState immediately reflects the newly archived note!
	snap := fx.st.Snapshot()
	if len(snap.Notes) != 1 || snap.Notes[0].ID != importedID {
		t.Fatalf("expected AppState refreshed with 1 imported note (%s), got %+v", importedID, snap.Notes)
	}

	// Guard against accidental duplicate imports.
	secondID, err := sess.SaveToMote(nil)
	if err != nil || secondID != importedID {
		t.Fatalf("repeat SaveToMote got (%q, %v), want (%q, nil)", secondID, err, importedID)
	}
	allNotes, _ := fx.ops.ListNotes(ctx, noteops.ListNotesInput{})
	if len(allNotes.Notes) != 1 {
		t.Fatalf("repeat SaveToMote must not create duplicate notes, got %d", len(allNotes.Notes))
	}

	// 4. Click "Saved in Mote · Open" -> focuses main Mote window directly on the imported note!
	if err := tt.Click("Saved in Mote · Open"); err != nil {
		t.Fatalf("click Saved in Mote · Open: %v", err)
	}
	tt.Frame()
	if openedInMainID != importedID {
		t.Fatalf("OpenNoteInMainWindow received %q, want %q", openedInMainID, importedID)
	}
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != importedID {
		t.Fatalf("expected main App focused on imported note %s, got route=%v target=%+v",
			importedID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
}

func TestExternalMDSaveToMoteIntoChosenFolderViaChevronPopover(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	workFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Research"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	extDir := t.TempDir()
	imgBytes := makeSamplePNG(t, 20, 20, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	imgSum := sha256.Sum256(imgBytes)
	imgSHA := hex.EncodeToString(imgSum[:])
	if err := os.WriteFile(filepath.Join(extDir, "chart.png"), imgBytes, 0o644); err != nil {
		t.Fatalf("WriteFile chart.png: %v", err)
	}

	// File without leading H1 -> title falls back cleanly to filename stem ("weekly-notes").
	mdPath := filepath.Join(extDir, "weekly-notes.md")
	if err := os.WriteFile(mdPath, []byte("Summary paragraph with #quarterly tag.\n\n![Chart](chart.png)\n"), 0o644); err != nil {
		t.Fatalf("WriteFile weekly-notes.md: %v", err)
	}

	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer sess.Close()

	tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// Open the destination folder picker popover via the chevron button ▾!
	if err := tt.Click("Choose destination folder"); err != nil {
		t.Fatalf("click Choose destination folder: %v", err)
	}
	tt.Frame()

	if !tt.HasText("Workspace (Root)") || !tt.HasText("Research") {
		t.Fatalf("expected folder picker popover with Workspace (Root) and Research, texts=%v", tt.Texts())
	}

	// Click the "Research" folder item -> immediately imports into that folder!
	if err := tt.Click("Research"); err != nil {
		t.Fatalf("click Research folder in popover: %v", err)
	}
	tt.Frame()
	tt.Frame()

	importedID := sess.ImportedNoteID()
	if importedID == "" {
		t.Fatal("expected note imported into Research folder")
	}
	got, err := fx.ops.GetNote(ctx, importedID)
	if err != nil || got == nil {
		t.Fatalf("GetNote: %v", err)
	}
	if got.Title != "weekly-notes" {
		t.Fatalf("Title = %q, want %q", got.Title, "weekly-notes")
	}
	if got.FolderID == nil || *got.FolderID != workFolder.ID {
		t.Fatalf("FolderID = %v, want %q", got.FolderID, workFolder.ID)
	}
	if len(got.Tags) != 0 {
		t.Fatalf("expected body #quarterly not auto-extracted as tag, got %v", got.Tags)
	}
	if _, err := fx.blobSvc.GetMetadata(ctx, imgSHA); err != nil {
		t.Fatalf("expected local relative chart.png uploaded to blob.Service: %v", err)
	}
}

func TestExternalMDMissingFileStateAndVisualRenderAllThemes(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	// 1. Missing file renders calm error state without panic.
	missingPath := filepath.Join(t.TempDir(), "does-not-exist.md")
	missingSess := fx.app.NewExternalMDSession(missingPath, ExternalMDHooks{})
	defer missingSess.Close()

	if missingSess.LoadError() == "" {
		t.Fatal("expected non-empty LoadError for missing file")
	}
	ttErr := ui.NewTesterWith(missingSess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttErr.Frame()
	if !ttErr.HasText("Could not open Markdown file") {
		t.Fatalf("expected calm error message for missing file, texts=%v", ttErr.Texts())
	}

	// 2. Full visual render pass across Apple Glass & Crafted Minimal Light/Dark at 2x Retina.
	mdPath := filepath.Join(t.TempDir(), "preview.md")
	content := strings.Join([]string{
		"# Launch Checklist",
		"",
		"Standalone Markdown viewer with **Save to Mote**.",
		"",
		"- [x] Independent standalone window",
		"- [x] Lossless disk round-trip on ⌘S",
		"- [ ] Archive into workspace folder",
		"",
		"```go",
		"fmt.Println(\"hello mote\")",
		"```",
	}, "\n")
	if err := os.WriteFile(mdPath, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile preview.md: %v", err)
	}

	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer sess.Close()

	outDir := os.Getenv("MOTE_EXTMD_PREVIEW_DIR")

	for _, tc := range []struct {
		name    string
		dark    bool
		surface theme.SurfacePreset
	}{
		{"extmd_glass_light.png", false, theme.SurfaceGlass},
		{"extmd_glass_dark.png", true, theme.SurfaceGlass},
		{"extmd_minimal_light.png", false, theme.SurfaceMinimal},
		{"extmd_minimal_dark.png", true, theme.SurfaceMinimal},
	} {
		if tc.dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		fx.app.SetSurfaceMaterial(tc.surface)

		tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
			Dark:        tc.dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()

		img := tt.Image()
		if img == nil || img.Bounds().Dx() != 1640 || img.Bounds().Dy() != 1440 {
			t.Fatalf("%s: expected 2x Retina 1640x1440 image, got %v", tc.name, img)
		}
		if outDir != "" {
			writeTestPNG(t, outDir, tc.name, img)
		}
	}
}

func TestExternalMDCloseGuardSaveDiscardCancelAndEnterSafety(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	extDir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	mdPath := filepath.Join(extDir, "draft.md")
	origContent := "# Draft Plan\n\nOriginal content on disk.\n"
	if err := os.WriteFile(mdPath, []byte(origContent), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var (
		closeCalls      int
		forceCloseCalls int
		editedHistory   []bool
	)
	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{
		SetDocumentEdited: func(edited bool) { editedHistory = append(editedHistory, edited) },
		CloseWindow:       func() { closeCalls++ },
		ForceCloseWindow:  func() { forceCloseCalls++ },
	})
	defer sess.Close()

	tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// 1. Clean close proceeds immediately without opening prompt.
	if !sess.RequestClose() {
		t.Fatal("expected clean session RequestClose() == true")
	}
	if sess.IsClosePromptOpen() {
		t.Fatal("clean close must not open unsaved close prompt")
	}

	// 2. Edit document -> dirty == true -> RequestClose() intercepts and opens Save / Discard / Cancel prompt.
	sess.Editor().Focus()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Type("Unsaved draft line. ")
	tt.Frame()

	if !sess.IsDirty() {
		t.Fatal("expected dirty == true after editing")
	}
	if len(editedHistory) == 0 || !editedHistory[len(editedHistory)-1] {
		t.Fatalf("expected SetDocumentEdited(true) notified, history=%v", editedHistory)
	}

	if sess.RequestClose() {
		t.Fatal("expected dirty session RequestClose() == false to block immediate close")
	}
	tt.Frame()

	if !sess.IsClosePromptOpen() {
		t.Fatal("expected IsClosePromptOpen() == true after dirty RequestClose()")
	}
	if !tt.HasText("Save changes to draft.md?") || !tt.HasText("Your edits haven't been saved to disk yet.") {
		t.Fatalf("expected calm unsaved close title & subtitle, texts=%v", tt.Texts())
	}
	if !tt.HasText("Save & Close") || !tt.HasText("Discard") || !tt.HasText("Cancel") {
		t.Fatalf("expected Save & Close / Discard / Cancel buttons, texts=%v", tt.Texts())
	}

	// 3. Bare Enter MUST NOT trigger Discard, close the window, or silently touch disk!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !sess.IsClosePromptOpen() || forceCloseCalls != 0 || closeCalls != 0 {
		t.Fatalf("bare Enter must not trigger Discard or close window: promptOpen=%v force=%d close=%d",
			sess.IsClosePromptOpen(), forceCloseCalls, closeCalls)
	}
	diskNow, _ := os.ReadFile(mdPath)
	if string(diskNow) != origContent {
		t.Fatalf("bare Enter must not modify disk file, got:\n%s", string(diskNow))
	}

	// 4. Esc dismisses prompt without closing window and preserves edits.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if sess.IsClosePromptOpen() || forceCloseCalls != 0 || closeCalls != 0 || !sess.IsDirty() {
		t.Fatalf("Esc should dismiss prompt and stay open with edits intact: prompt=%v force=%d close=%d dirty=%v",
			sess.IsClosePromptOpen(), forceCloseCalls, closeCalls, sess.IsDirty())
	}

	// 5. Cancel button dismisses prompt without closing window.
	if sess.RequestClose() {
		t.Fatal("expected second dirty RequestClose() == false")
	}
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	if sess.IsClosePromptOpen() || forceCloseCalls != 0 || closeCalls != 0 || !sess.IsDirty() {
		t.Fatalf("Cancel should dismiss prompt and keep editing: prompt=%v force=%d close=%d dirty=%v",
			sess.IsClosePromptOpen(), forceCloseCalls, closeCalls, sess.IsDirty())
	}

	// 6. Discard button closes window via ForceCloseWindow WITHOUT touching disk!
	if sess.RequestClose() {
		t.Fatal("expected third dirty RequestClose() == false")
	}
	tt.Frame()
	if err := tt.Click("Discard"); err != nil {
		t.Fatalf("click Discard: %v", err)
	}
	tt.Frame()
	if sess.IsClosePromptOpen() || forceCloseCalls != 1 {
		t.Fatalf("Discard should close prompt and invoke ForceCloseWindow once: prompt=%v force=%d",
			sess.IsClosePromptOpen(), forceCloseCalls)
	}
	diskAfterDiscard, _ := os.ReadFile(mdPath)
	if string(diskAfterDiscard) != origContent {
		t.Fatalf("Discard must not touch disk file, got:\n%s", string(diskAfterDiscard))
	}

	// 7. Save & Close atomically writes edits to disk, clears dirty, and closes via ForceCloseWindow!
	forceCloseSave := 0
	sessSave := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{
		ForceCloseWindow: func() { forceCloseSave++ },
	})
	defer sessSave.Close()

	ttSave := ui.NewTesterWith(sessSave.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttSave.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	ttSave.Frame()
	ttSave.Frame()

	sessSave.Editor().Focus()
	ttSave.Frame()
	ttSave.Key(0, ui.KeyDown)
	ttSave.Frame()
	ttSave.Type("Saved via close prompt. ")
	ttSave.Frame()

	if sessSave.RequestClose() {
		t.Fatal("expected dirty sessSave RequestClose() == false")
	}
	ttSave.Frame()
	if err := ttSave.Click("Save & Close"); err != nil {
		t.Fatalf("click Save & Close: %v", err)
	}
	ttSave.Frame()
	if forceCloseSave != 1 || sessSave.IsDirty() || sessSave.IsClosePromptOpen() {
		t.Fatalf("Save & Close should save, clear dirty, and force-close: force=%d dirty=%v prompt=%v",
			forceCloseSave, sessSave.IsDirty(), sessSave.IsClosePromptOpen())
	}
	diskAfterSave, err := os.ReadFile(mdPath)
	if err != nil || !strings.Contains(string(diskAfterSave), "Saved via close prompt.") {
		t.Fatalf("expected Save & Close edits written to disk, got %q err=%v", string(diskAfterSave), err)
	}

	// 8. Save failure inside Save & Close shows error toast and keeps window open!
	failPath := filepath.Join(extDir, "cannot-write.md")
	if err := os.WriteFile(failPath, []byte("# Fail Test\n\nBody.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failPath: %v", err)
	}
	forceCloseFail := 0
	sessFail := fx.app.NewExternalMDSession(failPath, ExternalMDHooks{
		ForceCloseWindow: func() { forceCloseFail++ },
	})
	defer sessFail.Close()

	ttFail := ui.NewTesterWith(sessFail.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttFail.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	ttFail.Frame()
	ttFail.Frame()

	sessFail.Editor().Focus()
	ttFail.Frame()
	ttFail.Key(0, ui.KeyDown)
	ttFail.Frame()
	ttFail.Type("Blocked write. ")
	ttFail.Frame()

	// Replace failPath with a non-empty directory so atomic rename / write fails reliably on all POSIX platforms.
	if err := os.Remove(failPath); err != nil {
		t.Fatalf("Remove failPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(failPath, "nested"), 0o755); err != nil {
		t.Fatalf("MkdirAll failPath dir: %v", err)
	}

	if sessFail.RequestClose() {
		t.Fatal("expected dirty sessFail RequestClose() == false")
	}
	ttFail.Frame()
	if err := ttFail.Click("Save & Close"); err != nil {
		t.Fatalf("click Save & Close (failure case): %v", err)
	}
	ttFail.Frame()
	if forceCloseFail != 0 {
		t.Fatalf("Save & Close failure must keep window open, got forceClose=%d", forceCloseFail)
	}
	if !sessFail.IsDirty() {
		t.Fatal("Save & Close failure must preserve dirty == true")
	}
	if !ttFail.HasText("Failed to save file") {
		t.Fatalf("expected honest error toast on failed Save & Close, texts=%v", ttFail.Texts())
	}
}

func TestExternalMDHonestPostImportSyncUpdateAndDeletedFallback(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	extDir := filepath.Join(t.TempDir(), "specs")
	assetsDir := filepath.Join(extDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll assets: %v", err)
	}
	img1 := makeSamplePNG(t, 32, 24, color.RGBA{R: 59, G: 130, B: 246, A: 255})
	img2 := makeSamplePNG(t, 28, 28, color.RGBA{R: 234, G: 88, B: 12, A: 255})
	img2Sum := sha256.Sum256(img2)
	img2SHA := hex.EncodeToString(img2Sum[:])
	if err := os.WriteFile(filepath.Join(assetsDir, "first.png"), img1, 0o644); err != nil {
		t.Fatalf("WriteFile first.png: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "extra.png"), img2, 0o644); err != nil {
		t.Fatalf("WriteFile extra.png: %v", err)
	}

	mdPath := filepath.Join(extDir, "sync-doc.md")
	if err := os.WriteFile(mdPath, []byte("# Sync Spec\n\nVersion one.\n\n![First](assets/first.png)\n"), 0o644); err != nil {
		t.Fatalf("WriteFile sync-doc.md: %v", err)
	}

	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer sess.Close()

	tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// 1. Initial "Save to Mote" transitions cleanly to green synced "Saved in Mote · Open".
	if err := tt.Click("Save to Mote"); err != nil {
		t.Fatalf("click Save to Mote: %v", err)
	}
	tt.Frame()
	tt.Frame()

	importedID := sess.ImportedNoteID()
	if importedID == "" || sess.IsImportedOutOfSync() {
		t.Fatalf("expected synced post-import state, id=%q outOfSync=%v", importedID, sess.IsImportedOutOfSync())
	}
	if !tt.HasText("Saved in Mote · Open") || tt.HasText("Update in Mote") {
		t.Fatalf("expected calm green 'Saved in Mote · Open' right after import, texts=%v", tt.Texts())
	}

	// 2. Further edits immediately transition header out of stale green to honest "Update in Mote"!
	sess.Editor().Focus()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Type("Revised v2 ![Extra](assets/extra.png) ")
	tt.Frame()

	if !sess.IsImportedOutOfSync() {
		t.Fatal("expected IsImportedOutOfSync() == true immediately after editing post-import")
	}
	if !tt.HasText("Update in Mote") || tt.HasText("Saved in Mote · Open") {
		t.Fatalf("expected header transitioned from stale green to 'Update in Mote', texts=%v", tt.Texts())
	}

	// 3. Saving newer edits to disk clears disk dirty state, yet keeps "Update in Mote" honest!
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if sess.IsDirty() {
		t.Fatal("expected disk dirty cleared after ⌘S")
	}
	if !sess.IsImportedOutOfSync() || !tt.HasText("Update in Mote") {
		t.Fatalf("disk save alone must NOT mark Mote copy synced; outOfSync=%v texts=%v", sess.IsImportedOutOfSync(), tt.Texts())
	}

	// 4. Clicking "Update in Mote" updates existing Mote note + uploads newly referenced local image!
	if err := tt.Click("Update in Mote"); err != nil {
		t.Fatalf("click Update in Mote: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if sess.IsImportedOutOfSync() {
		t.Fatal("expected IsImportedOutOfSync() == false after clicking Update in Mote")
	}
	if sess.ImportedNoteID() != importedID {
		t.Fatalf("expected existing imported note updated in place: got %q want %q", sess.ImportedNoteID(), importedID)
	}
	if !tt.HasText("Saved in Mote · Open") || !tt.HasText("Updated in Mote") {
		t.Fatalf("expected synced pill and 'Updated in Mote' toast, texts=%v", tt.Texts())
	}

	updatedNote, err := fx.ops.GetNote(ctx, importedID)
	if err != nil || updatedNote == nil {
		t.Fatalf("GetNote after Update in Mote: %v", err)
	}
	if !strings.Contains(updatedNote.PlainText, "Revised v2") {
		t.Fatalf("expected updated Mote note to contain new edits, got %q", updatedNote.PlainText)
	}
	if _, err := fx.blobSvc.GetMetadata(ctx, img2SHA); err != nil {
		t.Fatalf("expected newly referenced local image extra.png uploaded to blob.Service: %v", err)
	}
	allNotes, _ := fx.ops.ListNotes(ctx, noteops.ListNotesInput{})
	if len(allNotes.Notes) != 1 {
		t.Fatalf("Update in Mote must update existing note without duplicates, got %d notes", len(allNotes.Notes))
	}

	// 5. If the imported note is trashed/deleted in Mote, "Update in Mote" gracefully creates a fresh copy!
	if _, err := fx.ops.DeleteNote(ctx, importedID, false); err != nil {
		t.Fatalf("DeleteNote (soft-delete/trash): %v", err)
	}
	_ = fx.st.Refresh(ctx)

	sess.Editor().Focus()
	tt.Frame()
	tt.Type("Fresh copy v3. ")
	tt.Frame()

	if !sess.IsImportedOutOfSync() || !tt.HasText("Update in Mote") {
		t.Fatalf("expected Update in Mote after editing post-trash, texts=%v", tt.Texts())
	}
	if err := tt.Click("Update in Mote"); err != nil {
		t.Fatalf("click Update in Mote (trashed fallback): %v", err)
	}
	tt.Frame()
	tt.Frame()

	freshID := sess.ImportedNoteID()
	if freshID == "" || freshID == importedID {
		t.Fatalf("expected graceful fallback to create a fresh note ID distinct from trashed %q, got %q", importedID, freshID)
	}
	if sess.IsImportedOutOfSync() || !tt.HasText("Saved in Mote · Open") {
		t.Fatalf("expected clean synced state after fallback fresh copy, outOfSync=%v texts=%v", sess.IsImportedOutOfSync(), tt.Texts())
	}
	freshNote, err := fx.ops.GetNote(ctx, freshID)
	if err != nil || freshNote == nil || freshNote.DeletedAt != nil {
		t.Fatalf("expected fresh note active in SQLite, got %+v err=%v", freshNote, err)
	}
	if !strings.Contains(freshNote.PlainText, "Fresh copy v3.") {
		t.Fatalf("expected fresh archived copy to contain latest edits, got %q", freshNote.PlainText)
	}
}

func TestExternalMDCompactPathHeaderPopoverAndDimmedCleanSave(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	nestedDir := filepath.Join(t.TempDir(), "projects", "docs")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	mdPath := filepath.Join(nestedDir, "guide.md")
	orig := "# Compact Header Guide\n\nClean document body.\n"
	if err := os.WriteFile(mdPath, []byte(orig), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var (
		closedCount  int
		revealedPath string
	)
	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{
		CloseWindow: func() { closedCount++ },
	})
	defer sess.Close()
	sess.SetRevealPathFunc(func(p string) error {
		revealedPath = p
		return nil
	})

	tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// 1. Compact parent folder badge shows "docs" + "guide.md" rather than cluttering topbar with full path.
	if sess.ParentDirName() != "docs" {
		t.Fatalf("ParentDirName() = %q, want %q", sess.ParentDirName(), "docs")
	}
	if !tt.HasText("guide.md") || !tt.HasText("docs") {
		t.Fatalf("expected crisp filename and compact parent folder badge in topbar, texts=%v", tt.Texts())
	}
	if tt.HasText(abbreviateHomeDir(nestedDir)) {
		t.Fatalf("topbar must not display long full parent directory path %q at rest, texts=%v", abbreviateHomeDir(nestedDir), tt.Texts())
	}

	// 2. Clean Save button is disabled/dimmed and ⌘S is a calm no-op (no misleading "Saved" toast flash).
	_ = tt.Click("Save")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if sess.toaster.Count() != 0 {
		t.Fatalf("clean Save click / ⌘S must not flash misleading 'Saved' toast, count=%d texts=%v", sess.toaster.Count(), tt.Texts())
	}

	// 3. Clicking compact parent folder pill opens full-path popover with Reveal in Finder & Copy path.
	if err := tt.Click("docs"); err != nil {
		t.Fatalf("click compact parent folder pill 'docs': %v", err)
	}
	tt.Frame()
	if !sess.IsPathPopoverOpen() {
		t.Fatal("expected path info popover open after clicking parent folder badge")
	}
	if !tt.HasText("File location") || !tt.HasText(revealInFinderLabel()) || !tt.HasText("Copy path") {
		t.Fatalf("expected path popover actions, texts=%v", tt.Texts())
	}

	// Esc dismisses ONLY the path popover without closing the window!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if sess.IsPathPopoverOpen() || closedCount != 0 {
		t.Fatalf("Esc must dismiss path popover without closing window: open=%v closed=%d", sess.IsPathPopoverOpen(), closedCount)
	}

	// Re-open popover -> Reveal in Finder invokes reveal handler cleanly.
	if err := tt.Click("docs"); err != nil {
		t.Fatalf("re-open parent folder popover: %v", err)
	}
	tt.Frame()
	if err := tt.Click(revealInFinderLabel()); err != nil {
		t.Fatalf("click %s: %v", revealInFinderLabel(), err)
	}
	tt.Frame()
	if revealedPath != mdPath || sess.IsPathPopoverOpen() {
		t.Fatalf("expected reveal invoked with %q and popover closed, got path=%q open=%v", mdPath, revealedPath, sess.IsPathPopoverOpen())
	}

	// Re-open popover -> Copy path writes exact disk path to clipboard and shows "Path copied" toast.
	if err := tt.Click("docs"); err != nil {
		t.Fatalf("re-open parent folder popover for Copy path: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Copy path"); err != nil {
		t.Fatalf("click Copy path: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != mdPath {
		t.Fatalf("clipboard = %q, want %q", got, mdPath)
	}
	if !tt.HasText("Path copied") || sess.IsPathPopoverOpen() {
		t.Fatalf("expected 'Path copied' confirmation toast and popover closed, texts=%v", tt.Texts())
	}

	// 4. Esc closes destination folder picker popover cleanly without closing the window!
	if err := tt.Click("Choose destination folder"); err != nil {
		t.Fatalf("open folder picker popover: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Workspace (Root)") {
		t.Fatalf("expected destination folder popover open, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("Workspace (Root)") || closedCount != 0 {
		t.Fatalf("Esc must dismiss folder picker popover without closing window: closed=%d texts=%v", closedCount, tt.Texts())
	}
}

func TestExternalMDIssue47VisualStatesRetina(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	docsDir := filepath.Join(t.TempDir(), "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	mdPath := filepath.Join(docsDir, "release-notes.md")
	content := strings.Join([]string{
		"# Release Notes v1.4",
		"",
		"Calm standalone Markdown editor with **honest sync** and safe close guard.",
		"",
		"- [x] Compact parent folder badge with Reveal in Finder & Copy path",
		"- [x] Honest Update in Mote re-sync after post-import edits",
		"- [ ] Guard unsaved disk edits on window close",
		"",
	}, "\n")
	if err := os.WriteFile(mdPath, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	outDir := os.Getenv("MOTE_EXTMD_ISSUE47_VERIFY_DIR")

	renderAndCheck := func(name string, dark bool, surface theme.SurfacePreset, setup func(s *ExternalMDSession, tt *ui.Tester)) {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		fx.app.SetSurfaceMaterial(surface)

		sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
		defer sess.Close()

		tt := ui.NewTesterWith(sess.View, 820, 720, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 48, Left: 68, Bottom: 30})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()

		if setup != nil {
			setup(sess, tt)
		}

		img := tt.Image()
		if img == nil || img.Bounds().Dx() != 1640 || img.Bounds().Dy() != 1440 {
			t.Fatalf("%s: expected 2x Retina 1640x1440 image, got %v", name, img)
		}
		if outDir != "" {
			writeTestPNG(t, outDir, name, img)
		}
	}

	// (a) Clean compact header (Light & Dark, Glass & Minimal)
	renderAndCheck("01_clean_header_glass_light.png", false, theme.SurfaceGlass, nil)
	renderAndCheck("02_clean_header_glass_dark.png", true, theme.SurfaceGlass, nil)
	renderAndCheck("03_clean_header_minimal_light.png", false, theme.SurfaceMinimal, nil)
	renderAndCheck("04_clean_header_minimal_dark.png", true, theme.SurfaceMinimal, nil)

	// (b) "Update in Mote" re-sync header + path popover (Light & Dark)
	setupUpdateInMote := func(s *ExternalMDSession, tt *ui.Tester) {
		if _, err := s.SaveToMote(nil); err != nil {
			t.Fatalf("SaveToMote: %v", err)
		}
		tt.Frame()
		s.Editor().Focus()
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Type("Updated paragraph after import. ")
		tt.Frame()
		// Dismiss Save to Mote toast so header & canvas are spotless for visual inspection.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
	}
	renderAndCheck("05_update_in_mote_glass_light.png", false, theme.SurfaceGlass, setupUpdateInMote)
	renderAndCheck("06_update_in_mote_glass_dark.png", true, theme.SurfaceGlass, setupUpdateInMote)

	// (b2) Path popover open (Light & Dark)
	setupPathPopover := func(s *ExternalMDSession, tt *ui.Tester) {
		if err := tt.Click("docs"); err != nil {
			t.Fatalf("click docs pill: %v", err)
		}
		tt.Frame()
	}
	renderAndCheck("07_path_popover_glass_light.png", false, theme.SurfaceGlass, setupPathPopover)
	renderAndCheck("08_path_popover_glass_dark.png", true, theme.SurfaceGlass, setupPathPopover)

	// (c) Unsaved close prompt (Save & Close / Discard / Cancel) in Light & Dark (Glass & Minimal)
	setupClosePrompt := func(s *ExternalMDSession, tt *ui.Tester) {
		s.Editor().Focus()
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Type("Pending local edits. ")
		tt.Frame()
		_ = s.RequestClose()
		tt.Frame()
	}
	renderAndCheck("09_close_prompt_glass_light.png", false, theme.SurfaceGlass, setupClosePrompt)
	renderAndCheck("10_close_prompt_glass_dark.png", true, theme.SurfaceGlass, setupClosePrompt)
	renderAndCheck("11_close_prompt_minimal_light.png", false, theme.SurfaceMinimal, setupClosePrompt)
	renderAndCheck("12_close_prompt_minimal_dark.png", true, theme.SurfaceMinimal, setupClosePrompt)
}

func testRGBADiffRatio(a, b *image.RGBA) float64 {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return 1.0
	}
	diff := 0
	total := a.Bounds().Dx() * a.Bounds().Dy()
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			diff++
		}
	}
	return float64(diff) / float64(total)
}

func TestExternalMDFirstFrameSettlesCleanlyAndDecodesLocalImagesAsync(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	extDir := t.TempDir()
	assetsDir := filepath.Join(extDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	img1Bytes := makeSamplePNG(t, 640, 320, color.RGBA{R: 59, G: 130, B: 246, A: 255})
	img1Sum := sha256.Sum256(img1Bytes)
	img1SHA := hex.EncodeToString(img1Sum[:])
	if err := os.WriteFile(filepath.Join(assetsDir, "hero.png"), img1Bytes, 0o644); err != nil {
		t.Fatalf("WriteFile hero.png: %v", err)
	}
	corruptBytes := []byte("not-a-valid-png-payload")
	corruptSum := sha256.Sum256(corruptBytes)
	corruptSHA := hex.EncodeToString(corruptSum[:])
	if err := os.WriteFile(filepath.Join(assetsDir, "broken.png"), corruptBytes, 0o644); err != nil {
		t.Fatalf("WriteFile broken.png: %v", err)
	}

	mdContent := strings.Join([]string{
		"# Local Markdown First-Frame Smoothness Spec",
		"",
		"> Multi-line blockquote describing how standalone external Markdown documents should measure and settle immediately without overlapping headings or blocking the UI thread on PNG decoding.",
		"",
		"- **Zero Overlap**: Multi-line bullet items with `inline_code` chips and CJK 混排内容 must settle cleanly on open.",
		"- **Async Local Images**: Local relative images decode off the UI thread while preserving exact aspect-ratio layout.",
		"",
		"![Hero Banner](assets/hero.png)",
		"",
		"![Broken Image](assets/broken.png)",
		"",
	}, "\n")
	mdPath := filepath.Join(extDir, "smooth.md")
	if err := os.WriteFile(mdPath, []byte(mdContent), 0o644); err != nil {
		t.Fatalf("WriteFile smooth.md: %v", err)
	}

	var invalidations atomic.Int32
	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{
		Invalidate: func() { invalidations.Add(1) },
	})
	defer sess.Close()

	// Wait for background pre-warm decoding of hero.png and failure detection of broken.png.
	deadline := time.Now().Add(2 * time.Second)
	var heroBmp *ui.Bitmap
	var corruptFailed bool
	for time.Now().Before(deadline) {
		if heroBmp == nil {
			if bmp, known := sess.getLocalImageBitmap(img1SHA, externalEditorImageMax); known && bmp != nil {
				heroBmp = bmp
			}
		}
		if !corruptFailed {
			_, _ = sess.getLocalImageBitmap(corruptSHA, externalEditorImageMax)
			corruptFailed = sess.isBlobUnavailable(corruptSHA)
		}
		if heroBmp != nil && corruptFailed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if heroBmp == nil {
		t.Fatal("expected hero.png to finish async decoding into localBitmaps")
	}
	if !corruptFailed {
		t.Fatal("expected corrupt broken.png to report unavailable after failed async decode")
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected async local image decode to trigger window Invalidate")
	}

	// Render standalone ExternalMDSession: must auto-settle cleanly with zero post-settle visual drift.
	frameCount := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		frameCount++
		sess.View(c)
	}, 820, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	settledFrames := frameCount
	if settledFrames < 2 || settledFrames > 4 {
		t.Fatalf("expected ExternalMDSession initial settle in 2..4 frames, got %d", settledFrames)
	}
	img1 := tt.Image()
	tt.Frame()
	img2 := tt.Image()
	if diff := testRGBADiffRatio(img1, img2); diff != 0 {
		t.Fatalf("expected 0.0000 pixel diff after initial settle, got %.4f", diff)
	}
	if _, err := fx.blobSvc.GetMetadata(context.Background(), img1SHA); err == nil {
		t.Fatal("async local image preview must never write into CAS blob storage")
	}
}
