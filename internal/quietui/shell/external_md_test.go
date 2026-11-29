package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image/color"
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

	// Verify in-memory image preview decodes cleanly without touching CAS!
	if bmp := sess.getLocalImageBitmap(imgSHA, 400); bmp == nil {
		t.Fatal("expected local relative PNG image to decode into in-memory preview bitmap")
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
	if !tt.HasText("Saved to disk") {
		t.Fatalf("expected 'Saved to disk' pill toast after ⌘S, texts=%v", tt.Texts())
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

	if !tt.HasText("Home (Root)") || !tt.HasText("Research") {
		t.Fatalf("expected folder picker popover with Home (Root) and Research, texts=%v", tt.Texts())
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
	if !slices.Contains(got.Tags, "quarterly") {
		t.Fatalf("expected inline #quarterly tag extracted, got %v", got.Tags)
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
