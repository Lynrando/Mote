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
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestPinnedNoteTwoSimultaneousIndependentSessionsAndPersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Sticky Alpha",
		ContentJSON: tiptap.MarkdownToDocBytes("Initial Alpha body"),
	})
	if err != nil {
		t.Fatalf("CreateNote Alpha: %v", err)
	}
	noteB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Sticky Beta",
		ContentJSON: tiptap.MarkdownToDocBytes("Initial Beta body"),
	})
	if err != nil {
		t.Fatalf("CreateNote Beta: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	var titleUpdatesA, titleUpdatesB []string
	sessA := fx.app.NewPinnedNoteSession(noteA.ID, PinnedNoteHooks{
		SetWindowTitle: func(title string) { titleUpdatesA = append(titleUpdatesA, title) },
	})
	defer sessA.Close()

	sessB := fx.app.NewPinnedNoteSession(noteB.ID, PinnedNoteHooks{
		SetWindowTitle: func(title string) { titleUpdatesB = append(titleUpdatesB, title) },
	})
	defer sessB.Close()

	if sessA.Editor() == sessB.Editor() {
		t.Fatal("each PinnedNoteSession must own an independent BlockEditorHandle")
	}

	ttA := ui.NewTesterWith(sessA.View, 460, 540, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttB := ui.NewTesterWith(sessB.View, 460, 540, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttA.Frame()
	ttA.Frame()
	ttB.Frame()
	ttB.Frame()

	// 1. Edit Note A title & body independently, then press ⌘S -> immediate synchronous persist + "Saved" toast.
	if err := ttA.Click("Pinned note title"); err != nil {
		t.Fatalf("click Alpha title: %v", err)
	}
	ttA.Frame()
	ttA.Type(" Updated")
	ttA.Frame()

	// Pressing Enter in title jumps straight to body BlockEditor!
	ttA.Key(0, ui.KeyEnter)
	ttA.Frame()
	ttA.Frame()
	ttA.Type("Prefix A: ")
	ttA.Frame()

	// ⌘S flushes Alpha immediately and shows "Saved" toast inside Alpha window.
	ttA.Key(ui.Cmd, ui.KeyS)
	ttA.Frame()
	if !ttA.HasText("Saved") {
		t.Fatalf("expected 'Saved' toast after ⌘S in Alpha window, texts=%v", ttA.Texts())
	}

	// 2. Edit Note B independently via body typing and verify 400ms debounced autosave persists Beta without disturbing Alpha.
	if err := ttB.Click("Pinned note title"); err != nil {
		t.Fatalf("click Beta title: %v", err)
	}
	ttB.Frame()
	ttB.Key(0, ui.KeyDown) // ↓ from title jumps to body
	ttB.Frame()
	ttB.Frame()
	ttB.Type("Checklist B ")
	ttB.Frame()

	if !sessB.IsDirty() {
		t.Fatal("expected sessB dirty immediately after typing")
	}

	// Wait for 400ms debounced autosave to persist Beta to SQLite.
	waitUntil(t, 2*time.Second, "Beta 400ms debounced autosave to SQLite", func() bool {
		got, err := fx.ops.GetNote(ctx, noteB.ID)
		return err == nil && got != nil && strings.Contains(got.PlainText, "Checklist B")
	})

	// Verify both notes persisted completely independently in SQLite with zero cross-contamination.
	gotA, err := fx.ops.GetNote(ctx, noteA.ID)
	if err != nil || gotA == nil {
		t.Fatalf("GetNote Alpha: %v", err)
	}
	if gotA.Title != "Sticky Alpha Updated" {
		t.Fatalf("Alpha Title = %q, want %q", gotA.Title, "Sticky Alpha Updated")
	}
	if !strings.Contains(gotA.PlainText, "Prefix A:") || strings.Contains(gotA.PlainText, "Checklist B") {
		t.Fatalf("unexpected Alpha body: %q", gotA.PlainText)
	}
	if len(titleUpdatesA) == 0 || titleUpdatesA[len(titleUpdatesA)-1] != "Sticky Alpha Updated" {
		t.Fatalf("expected window title synced for Alpha, got %v", titleUpdatesA)
	}

	gotB, err := fx.ops.GetNote(ctx, noteB.ID)
	if err != nil || gotB == nil {
		t.Fatalf("GetNote Beta: %v", err)
	}
	if gotB.Title != "Sticky Beta" {
		t.Fatalf("Beta Title = %q, want %q", gotB.Title, "Sticky Beta")
	}
	if !strings.Contains(gotB.PlainText, "Checklist B") || strings.Contains(gotB.PlainText, "Prefix A:") {
		t.Fatalf("unexpected Beta body: %q", gotB.PlainText)
	}
}

func TestPinnedNoteBidirectionalRealTimeSyncWithMainWindowAndCLI(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Start real in-process broker -> AppState change propagation!
	fx.st.Start(ctx)

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Sync Target",
		ContentJSON: tiptap.MarkdownToDocBytes("Original shared content"),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	// Open note in BOTH Main Window and Pinned Sticky Window simultaneously!
	fx.app.OpenNote(note.ID)
	ttMain := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttMain.Frame()
	ttMain.Frame()

	var latestWinTitle string
	sess := fx.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{
		SetWindowTitle: func(title string) { latestWinTitle = title },
	})
	defer sess.Close()

	ttPin := ui.NewTesterWith(sess.View, 460, 540, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttPin.Frame()
	ttPin.Frame()

	// --- Direction 1: Edit in Pinned Window -> Main Window updates live! ---
	if err := ttPin.Click("Pinned note title"); err != nil {
		t.Fatalf("click pinned title: %v", err)
	}
	ttPin.Frame()
	ttPin.Type(" [From Pin]")
	ttPin.Frame()
	ttPin.Key(ui.Cmd, ui.KeyS)
	ttPin.Frame()

	waitUntil(t, 2*time.Second, "Main Window receives live reload from Pinned Window edit", func() bool {
		ttMain.Frame()
		return fx.app.noteTitle == "Sync Target [From Pin]"
	})

	// --- Direction 2: Edit externally (Main Window / CLI / MCP via noteops.UpdateNote) -> Pinned Window updates live! ---
	extTitle := "Updated From Main & CLI"
	extJSON := json.RawMessage(tiptap.MarkdownToDocBytes("Synced back into the floating sticky note."))
	if _, err := fx.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		Title:       &extTitle,
		ContentJSON: &extJSON,
	}); err != nil {
		t.Fatalf("external UpdateNote: %v", err)
	}

	waitUntil(t, 2*time.Second, "Pinned Window receives live extReload from Main/CLI edit", func() bool {
		ttPin.Frame()
		return sess.Title() == extTitle &&
			strings.Contains(string(sess.Editor().GetDocumentJSON()), "Synced back into the floating sticky note.")
	})
	if latestWinTitle != extTitle {
		t.Fatalf("expected OS window title synced to %q, got %q", extTitle, latestWinTitle)
	}

	// --- Direction 3: Dirty-guard protects active typing in Pinned Window from external reload clobber ---
	// Dismiss the "Saved" toast with Esc first (verifying Esc dismisses toast without closing sticky note).
	ttPin.Key(0, ui.KeyEscape)
	ttPin.Frame()
	if err := ttPin.Click("Pinned note title"); err != nil {
		t.Fatalf("focus pinned title for dirty guard: %v", err)
	}
	ttPin.Frame()
	ttPin.Type(" WIP")
	ttPin.Frame()
	localTypedTitle := sess.Title()
	if !sess.IsDirty() || !strings.Contains(localTypedTitle, "WIP") {
		t.Fatalf("expected sess dirty with WIP after local edit, dirty=%v title=%q", sess.IsDirty(), localTypedTitle)
	}

	raceTitle := "External Concurrent Edit"
	if _, err := fx.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &raceTitle}); err != nil {
		t.Fatalf("concurrent UpdateNote: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	ttPin.Frame()
	if sess.Title() != localTypedTitle || sess.Title() == raceTitle {
		t.Fatalf("dirty local typing must not be overwritten by external event; got %q want %q", sess.Title(), localTypedTitle)
	}
}

func TestPinnedNoteTopbarControlsOpenInMainAndTrashRestoreFlow(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()
	fx.st.Start(ctx)

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Controls Note",
		ContentJSON: tiptap.MarkdownToDocBytes("Keep me visible on desktop."),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	alwaysOnTop := true
	openMainCount := 0
	closeCount := 0
	var openedMainNote string

	sess := fx.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{
		IsAlwaysOnTop: func() bool { return alwaysOnTop },
		ToggleAlwaysOnTop: func() bool {
			alwaysOnTop = !alwaysOnTop
			return alwaysOnTop
		},
		OpenInMainWindow: func() {
			openMainCount++
			openedMainNote = note.ID
			fx.app.FocusPinnedNoteInMain(note.ID)
		},
		CloseWindow: func() {
			closeCount++
		},
	})
	defer sess.Close()

	tt := ui.NewTesterWith(sess.View, 460, 540, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 42, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// 1. Always-on-top toggle button flips state and label/tooltip cleanly.
	if err := tt.Click("Unpin from top"); err != nil {
		t.Fatalf("click Unpin from top: %v", err)
	}
	tt.Frame()
	if alwaysOnTop {
		t.Fatal("expected alwaysOnTop=false after clicking Unpin from top")
	}
	if err := tt.Click("Always on top"); err != nil {
		t.Fatalf("click Always on top: %v", err)
	}
	tt.Frame()
	if !alwaysOnTop {
		t.Fatal("expected alwaysOnTop=true after clicking Always on top")
	}

	// 2. Make an unsaved edit, then click "Open in main window" -> must flush synchronously BEFORE focusing main window!
	if err := tt.Click("Pinned note title"); err != nil {
		t.Fatalf("click pinned title: %v", err)
	}
	tt.Frame()
	tt.Type(" + Flushed")
	tt.Frame()

	fx.app.OpenSettings() // verify Open in main exits Settings cleanly too!
	if err := tt.Click("Open in main window"); err != nil {
		t.Fatalf("click Open in main window: %v", err)
	}
	tt.Frame()

	if openMainCount != 1 || openedMainNote != note.ID {
		t.Fatalf("expected OpenInMainWindow called once for %s, got count=%d id=%q", note.ID, openMainCount, openedMainNote)
	}
	if fx.app.CurrentRoute() != RouteNote || fx.app.CurrentTarget().ID != note.ID {
		t.Fatalf("expected main App navigated to note %s, got route=%v target=%+v",
			note.ID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
	saved, err := fx.ops.GetNote(ctx, note.ID)
	if err != nil || saved == nil || saved.Title != "Controls Note + Flushed" {
		t.Fatalf("expected edits flushed synchronously before OpenInMainWindow, got %+v err=%v", saved, err)
	}

	// 3. Move note to Trash from Main Window -> pinned window transitions cleanly to calm Trash state!
	fx.app.DeleteNoteToTrash(note.ID)
	waitUntil(t, 2*time.Second, "Pinned window detects note moved to Trash", func() bool {
		tt.Frame()
		return sess.IsTrashed() && tt.HasText("This note was moved to Trash")
	})
	if !tt.HasText("Restore") || !tt.HasText("Close") {
		t.Fatalf("expected Restore and Close buttons in Trash state, texts=%v", tt.Texts())
	}

	// 4. Click "Restore" inside pinned window -> restores in SQLite and resumes live editing!
	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("click Restore: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if sess.IsTrashed() || tt.HasText("This note was moved to Trash") {
		t.Fatalf("expected pinned note restored to active editor, trashed=%v texts=%v", sess.IsTrashed(), tt.Texts())
	}
	restored, err := fx.ops.GetNote(ctx, note.ID)
	if err != nil || restored == nil || restored.DeletedAt != nil {
		t.Fatalf("expected note active in SQLite after Restore, got %+v err=%v", restored, err)
	}

	// 5. Topbar must NOT render a redundant custom × Close button (native traffic lights handle window close);
	// RequestClose still flushes & invokes CloseWindow hook cleanly.
	if err := tt.Click("Close"); err == nil {
		t.Fatal("Pinned Note topbar must NOT render a redundant custom × Close button")
	}
	sess.RequestClose()
	if closeCount != 1 {
		t.Fatalf("expected CloseWindow invoked once via RequestClose, got %d", closeCount)
	}
}

func TestPinnedNoteSingleSavedIndicatorAndNoTopbarClose(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Single Badge Sticky",
		ContentJSON: tiptap.MarkdownToDocBytes("Initial body"),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	sess := fx.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{})
	defer sess.Close()

	tt := ui.NewTesterWith(sess.View, 460, 540, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 42, Left: 68, Bottom: 30})
	tt.Frame()
	tt.Frame()

	// Topbar has Pin toggle + Open in main window, NO custom × Close button, and NO redundant "Pinned"/"Floating" text at rest.
	if err := tt.Click("Close"); err == nil {
		t.Fatal("Pinned Note topbar must NOT contain a custom × Close button")
	}
	hasExact := func(texts []string, want string) bool {
		for _, s := range texts {
			if strings.TrimSpace(s) == want {
				return true
			}
		}
		return false
	}
	if hasExact(tt.Texts(), "Pinned") || hasExact(tt.Texts(), "Floating") {
		t.Fatalf("Pinned Note topbar must stay quiet at rest without redundant Pinned/Floating badge, texts=%v", tt.Texts())
	}

	countSaved := func(texts []string) int {
		n := 0
		for _, s := range texts {
			if strings.TrimSpace(s) == "Saved" {
				n++
			}
		}
		return n
	}

	// 1. Edit title and press ⌘S -> exactly ONE "Saved" indicator in topbar (no duplicate bottom pill).
	if err := tt.Click("Pinned note title"); err != nil {
		t.Fatalf("click Pinned note title: %v", err)
	}
	tt.Frame()
	tt.Type(" Edited")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()

	if got := countSaved(tt.Texts()); got != 1 {
		t.Fatalf("expected exactly 1 'Saved' badge after ⌘S on dirty note, got %d (texts=%v)", got, tt.Texts())
	}

	// 2. Esc clears the "Saved" badge back to a quiet idle topbar without closing the window.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := countSaved(tt.Texts()); got != 0 || hasExact(tt.Texts(), "Pinned") || hasExact(tt.Texts(), "Floating") {
		t.Fatalf("expected Esc to clear 'Saved' status back to quiet idle topbar, savedCount=%d texts=%v", got, tt.Texts())
	}

	// 3. Pressing ⌘S on an already-clean note also shows exactly ONE "Saved" confirmation in topbar.
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if got := countSaved(tt.Texts()); got != 1 {
		t.Fatalf("expected exactly 1 'Saved' badge after ⌘S on clean note, got %d (texts=%v)", got, tt.Texts())
	}
}

func TestPinToDesktopEntryPointsAcrossShellUI(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	var pinnedIDs []string
	fx.app.SetOnPinNoteToDesktop(func(noteID string) {
		pinnedIDs = append(pinnedIDs, noteID)
	})

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// --- Entry Point 1: Note Topbar "Pin to desktop" button (also flushes unsaved edits!) ---
	fx.app.OpenNote(fx.richNoteID)
	tt.Frame()
	tt.Frame()

	// Make a pending local title edit in main window before clicking Pin to desktop.
	fx.app.noteTitle = "Flushed Before Pinning"
	fx.app.scheduleNoteSave(fx.richNoteID, fx.app.noteTitle, fx.app.noteEditor.GetDocumentJSON())
	tt.Frame()

	if err := tt.Click("Pin note to desktop"); err != nil {
		t.Fatalf("click Note Topbar Pin note to desktop: %v", err)
	}
	tt.Frame()

	if len(pinnedIDs) != 1 || pinnedIDs[0] != fx.richNoteID {
		t.Fatalf("topbar Pin note to desktop got %v, want [%s]", pinnedIDs, fx.richNoteID)
	}
	flushed, err := fx.ops.GetNote(ctx, fx.richNoteID)
	if err != nil || flushed == nil || flushed.Title != "Flushed Before Pinning" {
		t.Fatalf("expected pending main editor edit flushed before pinning, got %+v err=%v", flushed, err)
	}

	// --- Entry Point 2: Document "..." Menu must NOT duplicate adjacent Topbar "Pin to desktop" ---
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click More actions: %v", err)
	}
	tt.Frame()
	if tt.HasText("Pin to desktop") {
		t.Fatalf("expected docmenu NOT to duplicate adjacent Topbar 'Pin to desktop', texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.docMenuOpen {
		t.Fatal("expected docmenu to close on Escape")
	}

	// --- Entry Point 3: Sidebar Note Row context menu -> "Pin to desktop" ---
	// Open sidebar context menu for otherNote directly via RightClick on its sidebar row!
	fx.app.folderOpen[fx.rootFolderID] = true
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("GPU 渲染引擎说明"); err != nil {
		t.Fatalf("RightClick sidebar note row: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Pin to desktop") {
		t.Fatalf("expected 'Pin to desktop' in sidebar note context menu, texts=%v", tt.Texts())
	}
	if err := tt.Click("Pin to desktop"); err != nil {
		t.Fatalf("click sidebar Pin to desktop: %v", err)
	}
	tt.Frame()
	if len(pinnedIDs) != 2 || pinnedIDs[1] != fx.otherNoteID {
		t.Fatalf("sidebar Pin to desktop got %v, want second=%s", pinnedIDs, fx.otherNoteID)
	}

	// Verify whiteboard row context menu in sidebar does NOT show "Pin to desktop".
	if err := tt.RightClick("系统架构白板"); err != nil {
		t.Fatalf("RightClick sidebar whiteboard row: %v", err)
	}
	tt.Frame()
	if tt.HasText("Pin to desktop") {
		t.Fatalf("whiteboard sidebar context menu must not show 'Pin to desktop', texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// --- Entry Point 4: Home Note Card context menu -> "Pin to desktop" ---
	rootNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Home Card Pin Target",
		ContentJSON: tiptap.MarkdownToDocBytes("Card preview body"),
	})
	if err != nil {
		t.Fatalf("CreateNote rootNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	fx.app.OpenHome()
	fx.app.preloadHomePreviewSync(rootNote.ID)
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("Card preview body"); err != nil {
		t.Fatalf("RightClick Home note card: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Pin to desktop") {
		t.Fatalf("expected 'Pin to desktop' in Home note card context menu, texts=%v", tt.Texts())
	}
	if err := tt.Click("Pin to desktop"); err != nil {
		t.Fatalf("click Home card Pin to desktop: %v", err)
	}
	tt.Frame()
	if len(pinnedIDs) != 3 || pinnedIDs[2] != rootNote.ID {
		t.Fatalf("home card Pin to desktop got %v, want third=%s", pinnedIDs, rootNote.ID)
	}
}

func TestPinnedNoteVisualRenderAllThemes(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Daily Focus Sticky",
		ContentJSON: tiptap.MarkdownToDocBytes(strings.Join([]string{
			"Keep key context pinned right above your editor.",
			"",
			"- [x] Multi-window independent sticky sessions",
			"- [x] Bidirectional live sync with Main Window",
			"- [ ] Ship Mote v1.2 polish",
		}, "\n")),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	sess := fx.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{})
	defer sess.Close()

	outDir := os.Getenv("MOTE_PINNED_PREVIEW_DIR")
	if outDir == "" {
		outDir = filepath.Join(t.TempDir(), "pinned_previews")
	}
	renderCheck := func(name string, dark bool, surface theme.SurfacePreset) {
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		fx.app.SetSurfaceMaterial(surface)
		tt := ui.NewTesterWith(sess.View, 460, 540, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 42, Left: 68, Bottom: 30})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()

		img := tt.Image()
		if img == nil || img.Bounds().Dx() != 920 || img.Bounds().Dy() != 1080 {
			t.Fatalf("%s: expected 2x Retina 920x1080 image, got %v", name, img)
		}
		writeTestPNG(t, outDir, name, img)
	}

	renderCheck("pinned_glass_light.png", false, theme.SurfaceGlass)
	renderCheck("pinned_glass_dark.png", true, theme.SurfaceGlass)
	renderCheck("pinned_minimal_light.png", false, theme.SurfaceMinimal)
	renderCheck("pinned_minimal_dark.png", true, theme.SurfaceMinimal)
}

func writeTestPNG(t *testing.T, dir, name string, img *image.RGBA) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}
