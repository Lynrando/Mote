package shell

import (
	"context"
	"os"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/egoist/mygo/ui"
)

func TestInputUXRenameAutoFocusSelectAllAndSearchClear(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Original Note Name",
		Content: "Hello body",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Rename dialog must immediately focus the inner input AND select all text
	// so typing directly replaces the old name in 1 step (no dead focus on outer Row).
	fx.app.renameDlgOpen = true
	fx.app.renameDlgKind = rowMenuNote
	fx.app.renameDlgID = note.ID
	fx.app.renameDlgText = note.Title
	fx.app.renameDlgFocus = true
	tt.Frame()

	tt.Type("Renamed Note")
	tt.Frame()
	if fx.app.renameDlgText != "Renamed Note" {
		t.Fatalf("rename dialog text = %q, want %q (auto-focus + select-all failed)", fx.app.renameDlgText, "Renamed Note")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.renameDlgOpen {
		t.Fatal("expected rename dialog to close after Enter")
	}
	if sum, ok := fx.app.st.FindNote(note.ID); !ok || sum.Title != "Renamed Note" {
		t.Fatalf("note title after rename = %q (ok=%v), want %q", sum.Title, ok, "Renamed Note")
	}

	// 2. Global search (⌘K): inline clear button clears query & keeps focus; reopen selects all.
	fx.app.searchOpen = true
	fx.app.searchQuery = ""
	fx.app.searchFocus = true
	tt.Frame()
	tt.Type("Renamed")
	tt.Frame()
	if fx.app.searchQuery != "Renamed" {
		t.Fatalf("searchQuery = %q, want %q", fx.app.searchQuery, "Renamed")
	}
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click inline search Clear: %v", err)
	}
	tt.Frame()
	if fx.app.searchQuery != "" {
		t.Fatalf("searchQuery after clear = %q, want empty", fx.app.searchQuery)
	}
	tt.Type("Second")
	tt.Frame()
	if fx.app.searchQuery != "Second" {
		t.Fatalf("search-input lost focus after clear: got %q, want %q", fx.app.searchQuery, "Second")
	}
	// Close and reopen with prior query preserved -> SelectAll replaces on type.
	fx.app.searchOpen = false
	tt.Frame()
	fx.app.searchOpen = true
	fx.app.searchFocus = true
	tt.Frame()
	tt.Type("Fresh")
	tt.Frame()
	if fx.app.searchQuery != "Fresh" {
		t.Fatalf("reopened search did not select-all: got %q, want %q", fx.app.searchQuery, "Fresh")
	}
	fx.app.searchOpen = false
	tt.Frame()

	// 3. Hidden Space search box must have 0pt horizontal shift when typing (inline clear button).
	fx.app.OpenHidden()
	tt.Frame()
	inBefore, ok := tt.Find("Search hidden items…")
	if !ok {
		t.Fatal("Search hidden items… input not found")
	}
	tt.ClickAt(inBefore.X+12, inBefore.Y+inBefore.H/2)
	tt.Type("secret")
	tt.Frame()
	inAfter, ok := tt.Find("Search hidden items…")
	if !ok {
		t.Fatal("Search hidden items… input not found after typing")
	}
	// Left edge must NOT move left (previously the external clear button shifted the box left by 32pt).
	if inBefore.X != inAfter.X {
		t.Fatalf("hidden search input X shifted on typing: before=%.1f after=%.1f", inBefore.X, inAfter.X)
	}
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click hidden inline Clear: %v", err)
	}
	tt.Frame()
	hs := fx.app.hiddenUI()
	hiddenStateMu.Lock()
	gotHiddenQ := hs.searchQuery
	hiddenStateMu.Unlock()
	if gotHiddenQ != "" {
		t.Fatalf("hidden searchQuery after inline clear = %q, want empty", gotHiddenQ)
	}
}

func TestInputUXSyncPassphraseEnterAdvancesAndToggleResets(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenSettingsSection(settingsSecSyncData)
	st := fx.app.settingsUI()
	st.lastScrollSec = settingsSecSyncData
	st.scroll.Y = 0
	settingsStateMu.Lock()
	st.syncAuth.OpenSetup("/tmp/mote-sync-demo", "Sync enabled")
	settingsStateMu.Unlock()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 960, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Type in first passphrase input and press Enter -> focus jumps to confirm input.
	tt.Type("my-passphrase-1")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	tt.Type("mismatch-pass")
	tt.Frame()

	settingsStateMu.Lock()
	gotPass := st.syncAuth.passDraft
	gotConfirm := st.syncAuth.confirmDraft
	settingsStateMu.Unlock()
	if gotPass != "my-passphrase-1" || gotConfirm != "mismatch-pass" {
		t.Fatalf("Enter did not advance to confirm field: pass=%q confirm=%q", gotPass, gotConfirm)
	}

	// Toggle password visibility on first input.
	if err := tt.Click("Show passphrase"); err != nil {
		t.Fatalf("click Show passphrase: %v", err)
	}
	tt.Frame()
	settingsStateMu.Lock()
	showPass := st.syncAuth.showPass
	settingsStateMu.Unlock()
	if !showPass {
		t.Fatal("expected showPass to toggle true")
	}

	// Submit with mismatch sets errText, and Cancel resets showPass to false.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	settingsStateMu.Lock()
	errText := st.syncAuth.errText
	settingsStateMu.Unlock()
	if errText == "" {
		t.Fatal("expected mismatch errText after submit")
	}

	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	settingsStateMu.Lock()
	afterShow := st.syncAuth.showPass
	settingsStateMu.Unlock()
	if afterShow {
		t.Fatal("expected showPass to reset false on cancel")
	}
}

func TestInputUXCommentFastSubmitClearsEditorBuffer(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	fx.app.commentsDrawerOpen = true
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	r, ok := tt.Find("Add a page comment…")
	if !ok {
		t.Fatal("Add a page comment… textarea not found")
	}
	tt.ClickAt(r.X+16, r.Y+10)
	tt.Frame()
	// Type and immediately press Enter WITHOUT an intermediate Frame() to simulate
	// fast typing where nativeDirty is still true when OnTextKey fires.
	tt.Type("Quick feedback")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if fx.app.drawerNewCommentDraft != "" {
		t.Fatalf("drawerNewCommentDraft bounced back after fast Enter submit: got %q, want empty", fx.app.drawerNewCommentDraft)
	}
}

func TestInputUXRetinaVerify(t *testing.T) {
	outDir := os.Getenv("MOTE_INPUT_UX_VERIFY_DIR")
	if outDir == "" {
		t.Skip("set MOTE_INPUT_UX_VERIFY_DIR to export 2x Retina input UX verification screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Quarterly Product Roadmap",
		Content: "Body content for visual check.",
	})
	if err != nil {
		t.Fatal(err)
	}
	hiddenNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Private Tax Notes",
		Content: "Hidden content.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.ops.SetNoteHidden(ctx, hiddenNote.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	capture := func(style theme.SurfacePreset, dark bool, name string, prep func(tt *ui.Tester)) {
		t.Helper()
		fx.app.SetSurfaceMaterial(style)
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		if prep != nil {
			prep(tt)
		}
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, name, tt.Image())
	}

	// 1. Rename dialog (auto-focused + SelectAll highlight) - Glass Light
	capture(theme.SurfaceGlass, false, "input_ux_01_rename_selectall_light.png", func(tt *ui.Tester) {
		fx.app.OpenNote(note.ID)
		fx.app.renameDlgOpen = true
		fx.app.renameDlgKind = rowMenuNote
		fx.app.renameDlgID = note.ID
		fx.app.renameDlgText = note.Title
		fx.app.renameDlgFocus = true
	})
	fx.app.renameDlgOpen = false

	// 2. Global search ⌘K with query & inline clear button - Glass Light
	capture(theme.SurfaceGlass, false, "input_ux_02_search_clearable_light.png", func(tt *ui.Tester) {
		fx.app.searchOpen = true
		fx.app.searchQuery = ""
		fx.app.searchFocus = true
		tt.Frame()
		tt.Type("Roadmap")
	})
	fx.app.searchOpen = false

	// 3. Hidden Space inline clearable pill search (0pt shift) - Glass Dark
	capture(theme.SurfaceGlass, true, "input_ux_03_hidden_search_clear_dark.png", func(tt *ui.Tester) {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.searchFocus = true
		hs.searchQuery = "Tax"
		hiddenStateMu.Unlock()
	})

	// 4. Settings: Sync passphrase panel with password eye toggle + invalid mismatch (Light & Dark)
	capture(theme.SurfaceGlass, false, "input_ux_04_settings_pw_invalid_light.png", func(tt *ui.Tester) {
		fx.app.OpenSettingsSection(settingsSecAppear)
		st := fx.app.settingsUI()
		st.lastScrollSec = settingsSecAppear
		st.scroll.Y = 380
		settingsStateMu.Lock()
		st.syncAuth.OpenSetup("/Users/shaw/iCloud/MoteSync", "Sync enabled")
		st.syncAuth.passDraft = "correct-horse-99"
		st.syncAuth.confirmDraft = "wrong-pass"
		st.syncAuth.showPass = true
		st.syncAuth.errText = "Passphrases do not match."
		settingsStateMu.Unlock()
	})
	capture(theme.SurfaceGlass, true, "input_ux_05_settings_pw_invalid_dark.png", func(tt *ui.Tester) {
		fx.app.OpenSettingsSection(settingsSecAppear)
		st := fx.app.settingsUI()
		st.lastScrollSec = settingsSecAppear
		st.scroll.Y = 380
		settingsStateMu.Lock()
		st.syncAuth.OpenSetup("/Users/shaw/iCloud/MoteSync", "Sync enabled")
		st.syncAuth.passDraft = "correct-horse-99"
		st.syncAuth.confirmDraft = "wrong-pass"
		st.syncAuth.showPass = true
		st.syncAuth.errText = "Passphrases do not match."
		settingsStateMu.Unlock()
	})

	// 5. Settings → Shortcuts: Hotkey recorder active state without thick ShadowRing (Glass Light)
	capture(theme.SurfaceGlass, false, "input_ux_06_hotkey_recording_light.png", func(tt *ui.Tester) {
		fx.app.OpenSettingsSection(settingsSecShortcuts)
		st := fx.app.settingsUI()
		st.lastScrollSec = settingsSecShortcuts
		st.scroll.Y = 0
		settingsStateMu.Lock()
		st.hotkeyRecording = true
		settingsStateMu.Unlock()
	})

	fx.app.SetThemeMode(contracts.ThemeLight)
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
}
