package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func makeTinyTestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// Regression test for [P0-4]: failed Pinned Note autosave must restore dirty state and preserve pending edits.
func TestPinnedNoteAutosaveFailureRestoresDirty(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Sticky Original",
		ContentJSON: tiptap.MarkdownToDocBytes("Original content"),
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	sess := fx.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{})
	defer sess.Close()

	editedJSON := tiptap.MarkdownToDocBytes("Unsaved important draft")
	sess.scheduleSave("Sticky Edited", editedJSON)
	if !sess.IsDirty() {
		t.Fatal("expected session dirty after scheduleSave")
	}

	// Stop the debounce timer and force UpdateNote to fail with a missing ID without marking session missing.
	sess.mu.Lock()
	if sess.saveTimer != nil {
		sess.saveTimer.Stop()
		sess.saveTimer = nil
	}
	origID := sess.noteID
	sess.noteID = "nonexistent-note-id-for-autosave-error"
	sess.mu.Unlock()

	sess.persistPending()

	if !sess.IsDirty() {
		t.Fatal("expected dirty=true restored after persistPending failure")
	}
	sess.mu.Lock()
	gotPendingTitle := sess.pendingTitle
	gotPendingJSON := string(sess.pendingJSON)
	sess.noteID = origID
	sess.mu.Unlock()
	if gotPendingTitle != "Sticky Edited" || !strings.Contains(gotPendingJSON, "Unsaved important draft") {
		t.Fatalf("pending edits lost after autosave failure: title=%q json=%s", gotPendingTitle, gotPendingJSON)
	}

	// Subsequent Flush once backend recovers must persist the retained edit and clear dirty.
	if ok := sess.flushAndReport(); !ok {
		t.Fatal("expected flushAndReport to succeed after restoring valid noteID")
	}
	if sess.IsDirty() {
		t.Fatal("expected dirty=false after successful flush")
	}
	saved, err := fx.ops.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	if saved.Title != "Sticky Edited" {
		t.Fatalf("expected persisted title %q, got %q", "Sticky Edited", saved.Title)
	}
}

// Regression test for [P0-7]: External .md SaveToDisk materializes pasted in-memory images,
// avoids clobbering existing distinct files, rejects path traversal, and preserves dirty on failure.
func TestExternalMDSaveToDiskMaterializesPastedImagesAndGuardsTraversal(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	dir := t.TempDir()
	mdPath := filepath.Join(dir, "doc.md")
	initialMD := "# Hello\n\nInitial body.\n"
	if err := os.WriteFile(mdPath, []byte(initialMD), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	sess := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer sess.Close()

	// 1. Pasted image with empty filename -> materialized into assets/<sha>.png on SaveToDisk.
	pngBytes := makeTinyTestPNG(t, color.RGBA{R: 220, G: 60, B: 60, A: 255})
	uploaded, err := sess.uploadLocalImageBlob("", "image/png", pngBytes)
	if err != nil {
		t.Fatalf("uploadLocalImageBlob: %v", err)
	}
	docWithImg, err := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"sha256":  uploaded.SHA256,
					"caption": "Pasted diagram",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal docWithImg: %v", err)
	}
	sess.Editor().SetDocument("ext-test", docWithImg)
	sess.onEditorChange(contracts.EditorChange{ContentJSON: docWithImg})
	if !sess.IsDirty() {
		t.Fatal("expected dirty=true after inserting pasted image")
	}

	if err := sess.SaveToDisk(); err != nil {
		t.Fatalf("SaveToDisk failed: %v", err)
	}
	if sess.IsDirty() {
		t.Fatal("expected dirty=false after successful SaveToDisk")
	}

	expectedRel := "assets/" + uploaded.SHA256 + ".png"
	expectedAbs := filepath.Join(dir, "assets", uploaded.SHA256+".png")
	diskImg, err := os.ReadFile(expectedAbs)
	if err != nil {
		t.Fatalf("expected materialized image at %s: %v", expectedAbs, err)
	}
	if !bytes.Equal(diskImg, pngBytes) {
		t.Fatal("materialized image bytes mismatch")
	}
	sess.mu.Lock()
	gotAbs := sess.localImages[uploaded.SHA256].AbsPath
	sess.mu.Unlock()
	if gotAbs != expectedAbs {
		t.Fatalf("expected img.AbsPath=%q, got %q", expectedAbs, gotAbs)
	}
	savedMD, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("ReadFile saved md: %v", err)
	}
	if !strings.Contains(string(savedMD), expectedRel) {
		t.Fatalf("expected saved markdown to link %q, got:\n%s", expectedRel, string(savedMD))
	}

	// Reopening the file from disk resolves the materialized image cleanly.
	reopened := fx.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer reopened.Close()
	reopened.mu.Lock()
	reloadedImg := reopened.localImages[uploaded.SHA256]
	reopened.mu.Unlock()
	if reloadedImg == nil || reloadedImg.AbsPath == "" || !bytes.Equal(reloadedImg.Data, pngBytes) {
		t.Fatalf("expected reopened session to load materialized image, got %+v", reloadedImg)
	}

	// 2. Existing file collision with different bytes disambiguates instead of clobbering.
	existingPath := filepath.Join(dir, "assets", "shot.png")
	existingBytes := makeTinyTestPNG(t, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	if err := os.WriteFile(existingPath, existingBytes, 0o644); err != nil {
		t.Fatalf("seed existing shot.png: %v", err)
	}
	otherBytes := makeTinyTestPNG(t, color.RGBA{R: 20, G: 200, B: 90, A: 255})
	up2, err := sess.uploadLocalImageBlob("assets/shot.png", "image/png", otherBytes)
	if err != nil {
		t.Fatalf("uploadLocalImageBlob collision: %v", err)
	}
	docWithImg2, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": up2.SHA256},
			},
		},
	})
	sess.Editor().SetDocument("ext-test-2", docWithImg2)
	sess.onEditorChange(contracts.EditorChange{ContentJSON: docWithImg2})
	if err := sess.SaveToDisk(); err != nil {
		t.Fatalf("SaveToDisk with colliding filename failed: %v", err)
	}
	stillExisting, _ := os.ReadFile(existingPath)
	if !bytes.Equal(stillExisting, existingBytes) {
		t.Fatal("existing shot.png with different bytes must not be overwritten")
	}
	sess.mu.Lock()
	disambigTarget := sess.localImages[up2.SHA256].RawTarget
	disambigAbs := sess.localImages[up2.SHA256].AbsPath
	sess.mu.Unlock()
	if disambigTarget == "assets/shot.png" || disambigAbs == "" {
		t.Fatalf("expected disambiguated target, got raw=%q abs=%q", disambigTarget, disambigAbs)
	}
	if got, rErr := os.ReadFile(disambigAbs); rErr != nil || !bytes.Equal(got, otherBytes) {
		t.Fatalf("expected disambiguated image bytes written at %s (err=%v)", disambigAbs, rErr)
	}

	// 3. Path traversal outside parentDir aborts SaveToDisk without clearing dirty or mutating md file.
	prevMD, _ := os.ReadFile(mdPath)
	evilBytes := makeTinyTestPNG(t, color.RGBA{R: 99, G: 0, B: 200, A: 255})
	upEvil, err := sess.uploadLocalImageBlob("../escape.png", "image/png", evilBytes)
	if err != nil {
		t.Fatalf("uploadLocalImageBlob traversal: %v", err)
	}
	docWithEvil, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": upEvil.SHA256},
			},
		},
	})
	sess.Editor().SetDocument("ext-test-evil", docWithEvil)
	sess.onEditorChange(contracts.EditorChange{ContentJSON: docWithEvil})
	if err := sess.SaveToDisk(); err == nil {
		t.Fatal("expected SaveToDisk to reject path traversal '../escape.png'")
	}
	if !sess.IsDirty() {
		t.Fatal("expected dirty=true preserved when SaveToDisk fails image materialization")
	}
	if afterMD, _ := os.ReadFile(mdPath); !bytes.Equal(afterMD, prevMD) {
		t.Fatal("markdown file must remain untouched when image materialization fails")
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "escape.png")); !os.IsNotExist(statErr) {
		t.Fatalf("traversal target must never be created outside parentDir, statErr=%v", statErr)
	}
}

// Regression test for [P0-9]: Whiteboard NoteCard callbacks reject Trashed notes and reject Hidden notes outside RouteHidden.
func TestWhiteboardNoteCardGuardsHiddenAndTrashedNotes(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	hiddenNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Secret Plan",
		ContentJSON: tiptap.MarkdownToDocBytes("Classified"),
	})
	if err != nil {
		t.Fatalf("CreateNote hidden: %v", err)
	}
	if _, err := fx.ops.SetNoteHidden(ctx, hiddenNote.ID, true); err != nil {
		t.Fatalf("SetNoteHidden: %v", err)
	}

	trashedNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Old Draft",
		ContentJSON: tiptap.MarkdownToDocBytes("Deleted body"),
	})
	if err != nil {
		t.Fatalf("CreateNote trashed: %v", err)
	}
	if _, err := fx.ops.DeleteNote(ctx, trashedNote.ID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	deps := fx.app.buildWhiteboardDeps()
	fx.app.route = RouteWhiteboard

	// Trashed note rejected for fetch, save, and rename.
	if _, _, err := deps.FetchNoteJSON(trashedNote.ID); err == nil || !strings.Contains(err.Error(), "Trash") {
		t.Fatalf("expected Trash error for FetchNoteJSON, got %v", err)
	}
	if err := deps.SaveNoteJSON(trashedNote.ID, tiptap.MarkdownToDocBytes("Overwrite")); err == nil || !strings.Contains(err.Error(), "Trash") {
		t.Fatalf("expected Trash error for SaveNoteJSON, got %v", err)
	}
	if err := deps.RenameNote(trashedNote.ID, "Tampered"); err == nil || !strings.Contains(err.Error(), "Trash") {
		t.Fatalf("expected Trash error for RenameNote, got %v", err)
	}

	// Hidden note rejected on foreground canvas route.
	if _, _, err := deps.FetchNoteJSON(hiddenNote.ID); err == nil || !strings.Contains(strings.ToLower(err.Error()), "hidden") {
		t.Fatalf("expected hidden error for FetchNoteJSON on foreground route, got %v", err)
	}
	if err := deps.SaveNoteJSON(hiddenNote.ID, tiptap.MarkdownToDocBytes("Leak")); err == nil || !strings.Contains(strings.ToLower(err.Error()), "hidden") {
		t.Fatalf("expected hidden error for SaveNoteJSON on foreground route, got %v", err)
	}
	if err := deps.RenameNote(hiddenNote.ID, "Leak Title"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "hidden") {
		t.Fatalf("expected hidden error for RenameNote on foreground route, got %v", err)
	}

	// Hidden note allowed inside RouteHidden.
	fx.app.route = RouteHidden
	title, _, err := deps.FetchNoteJSON(hiddenNote.ID)
	if err != nil || title != "Secret Plan" {
		t.Fatalf("expected FetchNoteJSON allowed in RouteHidden, got title=%q err=%v", title, err)
	}
	// Trashed note remains rejected even inside RouteHidden.
	if _, _, err := deps.FetchNoteJSON(trashedNote.ID); err == nil || !strings.Contains(err.Error(), "Trash") {
		t.Fatalf("expected trashed note rejected in RouteHidden, got %v", err)
	}
}

// Regression test for [P1-22]: Embedded canvas modal title Esc reverts hidden canvas title,
// drops focus onto modal container (without saving), and second Esc closes the modal.
func TestWhiteboardModalTitleEscapeRevertsHiddenAndReleasesFocus(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	wb, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Hidden Map"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if _, err := fx.ops.SetWhiteboardHidden(ctx, wb.ID, true); err != nil {
		t.Fatalf("SetWhiteboardHidden: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	fx.app.openWhiteboardModal(wb.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Locate and click the floating modal title TextInput (top-left pill inside modal: Margin 24 + Left 16, Top 14).
	var titleRect ui.Rect
	for _, n := range tt.AccessAll() {
		if (n.Value == "Hidden Map" || n.Name == "Untitled Canvas" || n.Name == "Canvas title") && n.Bounds.W > 0 {
			titleRect = n.Bounds
			break
		}
	}
	if titleRect.W == 0 {
		// Direct coordinate click on the wb-modal-title-input inside wb-modal-title-pill.
		// Print access nodes on failure below if typing doesn't focus it.
		t.Fatalf("could not find wb-modal-title-input in accessibility tree; nodes=%+v", tt.AccessAll())
	}
	tt.ClickAt(titleRect.X+titleRect.W/2, titleRect.Y+titleRect.H/2)
	tt.Frame()
	tt.Type(" EDITED")
	tt.Frame()
	if !strings.Contains(fx.app.wbModalTitle, "EDITED") {
		t.Fatalf("expected draft title to include EDITED, got %q", fx.app.wbModalTitle)
	}

	// First Esc reverts hidden canvas title, keeps modal open, and moves focus off the input.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !fx.app.wbModalOpen {
		t.Fatal("first Esc inside title input must revert title without closing modal")
	}
	if fx.app.wbModalTitle != "Hidden Map" {
		t.Fatalf("expected title reverted to %q, got %q", "Hidden Map", fx.app.wbModalTitle)
	}
	gotWB, err := fx.ops.GetWhiteboard(ctx, wb.ID)
	if err != nil {
		t.Fatalf("GetWhiteboard: %v", err)
	}
	if gotWB.Title != "Hidden Map" {
		t.Fatalf("expected DB title unchanged %q, got %q", "Hidden Map", gotWB.Title)
	}

	// Second Esc closes the embedded canvas modal cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.wbModalOpen {
		t.Fatal("second Esc must close embedded canvas modal after focus moved off title input")
	}
}

// Regression test for [P1-24]: Hotkey validation rejects Shift-only chords and built-in conflicts.
func TestHotkeyRecorderRejectsShiftOnlyAndNewConflicts(t *testing.T) {
	// Shift-only chord must be rejected.
	if acc, errMsg, ok := validateRecordedQuickNoteHotkey(ui.Shift, ui.KeyA); ok || acc != "" || !strings.Contains(errMsg, "modifier key") {
		t.Fatalf("expected Shift+A rejected with modifier error, got acc=%q err=%q ok=%v", acc, errMsg, ok)
	}
	// Bare key must be rejected.
	if acc, errMsg, ok := validateRecordedQuickNoteHotkey(0, ui.KeySpace); ok || acc != "" || !strings.Contains(errMsg, "modifier key") {
		t.Fatalf("expected bare Space rejected, got acc=%q err=%q ok=%v", acc, errMsg, ok)
	}

	// Newly added built-in conflicts must be rejected.
	conflictCases := []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"Cmd+Shift+H (Hidden Space)", ui.Cmd | ui.Shift, ui.KeyH},
		{"Cmd+D (Duplicate block/element)", ui.Cmd, ui.KeyD},
		{"Ctrl+Cmd+D (Toggle dark mode)", ui.Ctrl | ui.Cmd, ui.KeyD},
		{"Cmd+Z (Undo)", ui.Cmd, ui.KeyZ},
		{"Cmd+Shift+Z (Redo)", ui.Cmd | ui.Shift, ui.KeyZ},
		{"Cmd+Shift+M (Add comment)", ui.Cmd | ui.Shift, ui.KeyM},
	}
	for _, tc := range conflictCases {
		if acc, errMsg, ok := validateRecordedQuickNoteHotkey(tc.mods, tc.key); ok || acc != "" || !strings.Contains(errMsg, "conflicts") {
			t.Fatalf("%s: expected conflict error, got acc=%q err=%q ok=%v", tc.name, acc, errMsg, ok)
		}
	}

	// Verify non-macOS modifier formatting (where ui.Cmd == ui.Ctrl) never duplicates "CmdOrCtrl+Ctrl+".
	if got := formatUIModsAndKeyAcceleratorWithCmd(ui.Ctrl|ui.Shift, ui.Ctrl, "H"); got != "CmdOrCtrl+Shift+H" {
		t.Fatalf("linux/windows Ctrl+Shift+H formatted as %q, want %q", got, "CmdOrCtrl+Shift+H")
	}
	if got := formatUIModsAndKeyAcceleratorWithCmd(ui.Ctrl, ui.Ctrl, "D"); got != "CmdOrCtrl+D" {
		t.Fatalf("linux/windows Ctrl+D formatted as %q, want %q", got, "CmdOrCtrl+D")
	}
	// Verify macOS modifier formatting (where ui.Cmd == ui.Super) keeps distinct Ctrl alongside CmdOrCtrl.
	if got := formatUIModsAndKeyAcceleratorWithCmd(ui.Super|ui.Ctrl, ui.Super, "D"); got != "CmdOrCtrl+Ctrl+D" {
		t.Fatalf("darwin Cmd+Ctrl+D formatted as %q, want %q", got, "CmdOrCtrl+Ctrl+D")
	}

	// Default and non-conflicting shortcuts remain accepted.
	if acc, errMsg, ok := validateRecordedQuickNoteHotkey(ui.Alt, ui.KeySpace); !ok || errMsg != "" || acc != config.DefaultQuickNoteHotkey {
		t.Fatalf("expected Alt+Space accepted, got acc=%q err=%q ok=%v", acc, errMsg, ok)
	}
	if acc, errMsg, ok := validateRecordedQuickNoteHotkey(ui.Cmd|ui.Shift, ui.KeyQ); !ok || errMsg != "" || acc != "CmdOrCtrl+Shift+Q" {
		t.Fatalf("expected Cmd+Shift+Q accepted, got acc=%q err=%q ok=%v", acc, errMsg, ok)
	}
}

// Regression test for [P2-1]: Onboarding Replay resets pending/modified hotkey flags and
// surface cards maintain constant height/width (0pt jitter) when toggled.
func TestOnboardingSurfaceOptionZeroJitterAndReplayReset(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	st := fx.app.onboardingUI()
	onboardingStateMu.Lock()
	st.pendingHotkeySet = true
	st.pendingHotkeyAcc = "CmdOrCtrl+Shift+Q"
	st.hotkeyModified = true
	st.hotkeyOverrideVal = "CmdOrCtrl+Shift+Q"
	st.syncDirErr = "stale error"
	onboardingStateMu.Unlock()

	fx.app.ReplayOnboarding()
	onboardingStateMu.Lock()
	if st.pendingHotkeySet || st.hotkeyModified || st.hotkeyOverrideVal != "" || st.syncDirErr != "" {
		onboardingStateMu.Unlock()
		t.Fatalf("ReplayOnboarding failed to reset hotkey/syncDirErr flags: %+v", st)
	}
	onboardingStateMu.Unlock()

	tt := ui.NewTesterWith(fx.app.MainView, 1180, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
	tt.Frame()
	tt.Frame()

	findBounds := func(name string) ui.Rect {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == name {
				return n.Bounds
			}
		}
		t.Fatalf("button %q not found", name)
		return ui.Rect{}
	}

	glassBefore := findBounds("Apple Glass")
	minBefore := findBounds("Crafted Minimal")

	fx.app.SetSurfaceMaterial(theme.SurfaceMinimal)
	tt.Frame()
	tt.Frame()

	glassAfter := findBounds("Apple Glass")
	minAfter := findBounds("Crafted Minimal")
	if glassBefore != glassAfter || minBefore != minAfter {
		t.Fatalf("surface option bounds jittered on switch: glass %+v->%+v minimal %+v->%+v",
			glassBefore, glassAfter, minBefore, minAfter)
	}
}

// Regression test for [P2-2]: Quick Note destination popover blocks ⌘S / ⌘↵ save-and-close
// while open, and Esc clears a.qnDestQuery when dismissing the popover.
func TestQuickNoteDestPopoverBlocksSaveAndEscClearsQuery(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	if _, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"}); err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	beforeCount := len(fx.st.Snapshot().Notes)
	closed := false
	fx.app.mu.Lock()
	fx.app.qnCloseFn = func() { closed = true }
	fx.app.mu.Unlock()
	fx.app.qnTitle = "Do not save while picker open"

	tt := ui.NewTesterWith(fx.app.QuickNoteView, 560, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Open destination popover and enter a filter query.
	if err := tt.Click("Destination: Workspace"); err != nil {
		t.Fatalf("click destination pill: %v", err)
	}
	tt.Frame()
	if !fx.app.qnDestMenuOpen {
		t.Fatal("expected destination popover open")
	}
	fx.app.qnDestQuery = "eng"
	tt.Frame()

	// ⌘S and ⌘↵ must NOT save or close while qn-dest-popover is open.
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()

	if closed {
		t.Fatal("Quick Note window closed while destination popover was open")
	}
	if !fx.app.qnDestMenuOpen {
		t.Fatal("destination popover should stay open after blocked ⌘S / ⌘↵")
	}
	if got := len(fx.st.Snapshot().Notes); got != beforeCount {
		t.Fatalf("expected no note created while destination popover open, count %d -> %d", beforeCount, got)
	}

	// Esc closes popover and clears qnDestQuery.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.qnDestMenuOpen {
		t.Fatal("expected Esc to close destination popover")
	}
	if fx.app.qnDestQuery != "" {
		t.Fatalf("expected Esc to clear qnDestQuery, got %q", fx.app.qnDestQuery)
	}
	if closed {
		t.Fatal("Esc closing destination popover must not close Quick Note window")
	}

	// handleQuickNoteEscape directly must also clear qnDestQuery.
	fx.app.qnDestMenuOpen = true
	fx.app.qnDestQuery = "stale"
	fx.app.handleQuickNoteEscape()
	if fx.app.qnDestMenuOpen || fx.app.qnDestQuery != "" {
		t.Fatalf("handleQuickNoteEscape must close popover and clear query, got open=%v query=%q",
			fx.app.qnDestMenuOpen, fx.app.qnDestQuery)
	}
}

// Regression test for [P1-24] UI & [P2-1]: Onboarding hotkey recorder reserves stable MinWidth,
// rejects Shift+A and Cmd+Shift+H in-UI, exposes Clear shortcut button, and Settings tab switch /
// cancelSettingsInlineEdit scope transient inline states cleanly.
func TestOnboardingHotkeyUIAndSettingsTransientScoping(t *testing.T) {
	fx := newEmptyWorkspaceFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1180, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	defaultLabel := formatOnboardingAccelerator(config.DefaultQuickNoteHotkey)
	var beforeW float32
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == defaultLabel {
			beforeW = n.Bounds.W
			break
		}
	}
	if beforeW < 128 {
		t.Fatalf("expected onboarding hotkey button width >= 128, got %.1f", beforeW)
	}

	if err := tt.Click(defaultLabel); err != nil {
		t.Fatalf("click onboarding hotkey button %q: %v", defaultLabel, err)
	}
	tt.Frame()

	var recW float32
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == "Press shortcut…" {
			recW = n.Bounds.W
			break
		}
	}
	if recW != beforeW {
		t.Fatalf("onboarding hotkey button width jumped when entering record mode: %.1f -> %.1f", beforeW, recW)
	}

	tt.Key(ui.Shift, ui.KeyA)
	tt.Frame()
	if !tt.HasText("Include at least one modifier key (⌥, ⌘, or ⌃)") {
		t.Fatalf("expected Shift+A modifier error in onboarding recorder; texts=%v", tt.Texts())
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyH)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "conflicts with an in-app shortcut") {
		t.Fatalf("expected Cmd+Shift+H conflict error in onboarding recorder; texts=%v", tt.Texts())
	}

	if err := tt.Click("Clear shortcut"); err != nil {
		t.Fatalf("click onboarding hotkey clear button: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := fx.st.Snapshot().DesktopSettings.QuickNoteHotkey; got != "" {
		t.Fatalf("expected hotkey cleared to empty string, got %q", got)
	}

	// Settings cancelSettingsInlineEdit scoping & tab switch reset.
	fx.app.finishOnboarding(true)
	fx.app.OpenSettings()
	fx.app.SetSettingsSection(settingsSecAppear)
	st := fx.app.settingsUI()
	settingsStateMu.Lock()
	st.editingSyncDir = true
	st.syncDirErr = "invalid path"
	st.syncMoreMenuOpen = true
	st.syncAuth.OpenSetup("/tmp/fake", "")
	settingsStateMu.Unlock()

	// Switching section directly via SetSettingsSection: Esc on Shortcuts must NOT consume invisible Appearance state.
	fx.app.SetSettingsSection(settingsSecShortcuts)
	if fx.app.cancelSettingsInlineEdit() {
		t.Fatal("cancelSettingsInlineEdit must ignore invisible Appearance inline state when on Shortcuts tab")
	}

	// Clicking a Settings tab clears editingSyncDir, syncDirErr, syncMoreMenuOpen, and syncAuth.
	fx.app.SetSettingsSection(settingsSecAppear)
	tt.Frame()
	if err := tt.Click("Shortcuts"); err != nil {
		t.Fatalf("click Shortcuts tab: %v", err)
	}
	tt.Frame()
	settingsStateMu.Lock()
	leaked := st.editingSyncDir || st.syncDirErr != "" || st.syncMoreMenuOpen || st.syncAuth.Active()
	settingsStateMu.Unlock()
	if leaked {
		t.Fatalf("expected tab switch to clear sync inline/menu/auth state, got %+v", st)
	}

	// Settings syncDir validation sets inline syncDirErr when editingSyncDir is open.
	fx.app.SetSettingsSection(settingsSecAppear)
	settingsStateMu.Lock()
	st.editingSyncDir = true
	st.syncDirDraft = "   "
	settingsStateMu.Unlock()
	fx.app.applySettingsSyncDir("   ", "Sync folder updated")
	settingsStateMu.Lock()
	gotErr := st.syncDirErr
	settingsStateMu.Unlock()
	if gotErr == "" {
		t.Fatal("expected inline syncDirErr set on blank path validation failure")
	}
}

