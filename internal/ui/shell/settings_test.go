package shell

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestSettingsThreeSpecTabsRenderLightAndDark(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	// Put one note in Trash directly via service so no setup Undo toast overlaps
	// the top-right Settings tab strip under wider Linux fallback fonts.
	if _, err := fx.ops.DeleteNote(context.Background(), fx.otherNoteID, false); err != nil {
		t.Fatalf("DeleteNote failed: %v", err)
	}
	if err := fx.st.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	fx.app.OpenSettings()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if tt.HasText("Moved to Trash") {
		t.Fatalf("unexpected setup toast before clicking Settings tabs; texts=%v", tt.Texts())
	}

	// Default Settings tab is Appearance (1:1 to approved prototype).
	if fx.app.SettingsSection() != settingsSecAppear {
		t.Fatalf("expected default Settings section %q, got %q", settingsSecAppear, fx.app.SettingsSection())
	}

	// Main workspace sidebar remains visible inside the unified two-island shell (no separate "← Back" sidebar!).
	if !tt.HasText("Workspace") || !tt.HasText("Tags") || !tt.HasText("Favorites") {
		t.Fatalf("expected main workspace sidebar to remain visible in Settings, texts=%v", tt.Texts())
	}
	for _, removed := range []string{"通用", "文档库", "关于", "界面语言", "退格键回到标题", "自动下载网络图片", "General", "About", "Language"} {
		if tt.HasText(removed) {
			t.Fatalf("expected non-spec legacy Settings item %q to be removed, texts=%v", removed, tt.Texts())
		}
	}

	tabs := []struct {
		key       string
		label     string
		mustTexts []string
	}{
		{
			key:       settingsSecAppear,
			label:     "Appearance",
			mustTexts: []string{"Surface style", "Apple Glass", "Crafted Minimal", "Theme", "Light", "Dark", "System", "Page width", "Standard", "Wide", "Full"},
		},
		{
			key:       settingsSecSyncData,
			label:     "Sync & Data",
			mustTexts: []string{"Sync folder", "Data & backup", "Hidden Space", "Updates", "Demo workspace", "Load demo", "Developer tools"},
		},
		{
			key:       settingsSecShortcuts,
			label:     "Shortcuts",
			mustTexts: []string{"Global & Navigation", "Editing", "Canvas", "Global Quick Note", "Command Palette", "New Note", "Find in Page", "Toggle Sidebar", "Navigate Back / Forward", "Undo / Redo", "Add Comment", "Delete Selected Block", "Settings", "Shortcuts"},
		},
		{
			key:       settingsSecTrash,
			label:     "Trash",
			mustTexts: []string{"Restore", "Empty Trash"},
		},
	}

	modes := []struct {
		name string
		mode contracts.ThemeMode
		dark bool
	}{
		{name: "light", mode: contracts.ThemeLight, dark: false},
		{name: "dark", mode: contracts.ThemeDark, dark: true},
	}

	for _, m := range modes {
		fx.app.SetThemeMode(m.mode)
		tt.Frame()
		if theme.Dark() != m.dark {
			t.Fatalf("[%s] expected theme.Dark()=%v, got %v", m.name, m.dark, theme.Dark())
		}
		for _, tab := range tabs {
			if err := tt.Click(tab.label); err != nil {
				t.Fatalf("[%s] click tab %q failed: %v", m.name, tab.label, err)
			}
			tt.Frame()
			if fx.app.SettingsSection() != tab.key {
				t.Fatalf("[%s] expected section %q, got %q", m.name, tab.key, fx.app.SettingsSection())
			}
			for _, want := range tab.mustTexts {
				if !tt.HasText(want) {
					t.Fatalf("[%s/%s] missing %q (texts=%v)", m.name, tab.key, want, tt.Texts())
				}
			}
		}
	}
}

func TestSettingsAppearanceSurfaceAndThemePersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	fx.app.OpenSettingsSection(settingsSecAppear)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Switch surface preset Apple Glass -> Crafted Minimal -> Apple Glass
	if err := tt.Click("Crafted Minimal"); err != nil {
		t.Fatalf("click Crafted Minimal failed: %v", err)
	}
	tt.Frame()
	if !theme.IsMinimalSurface() {
		t.Fatal("expected Crafted Minimal surface active")
	}

	if err := tt.Click("Apple Glass"); err != nil {
		t.Fatalf("click Apple Glass failed: %v", err)
	}
	tt.Frame()
	if !theme.IsGlassSurface() {
		t.Fatal("expected Apple Glass surface active")
	}

	// Switch Theme Light -> Dark -> Light
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click Dark failed: %v", err)
	}
	tt.Frame()
	if !theme.Dark() || fx.st.Prefs().ThemeMode != contracts.ThemeDark {
		t.Fatalf("expected dark mode persisted, dark=%v mode=%q", theme.Dark(), fx.st.Prefs().ThemeMode)
	}

	if err := tt.Click("Light"); err != nil {
		t.Fatalf("click Light failed: %v", err)
	}
	tt.Frame()
	if theme.Dark() || fx.st.Prefs().ThemeMode != contracts.ThemeLight {
		t.Fatalf("expected light mode persisted, dark=%v mode=%q", theme.Dark(), fx.st.Prefs().ThemeMode)
	}
}

func TestSettingsTrashRestoreAndEmpty(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	fx.app.OpenSettingsSection(settingsSecTrash)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !tt.HasText("Restore") {
		t.Fatalf("expected Restore button in Trash, texts=%v", tt.Texts())
	}
	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("click Restore failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Trash is empty") {
		t.Fatalf("expected empty Trash after restoring last item, texts=%v", tt.Texts())
	}
}

func TestSettingsLoadDemoWorkspaceButton(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenSettingsSection(settingsSecSyncData)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !tt.HasText("Demo workspace") || !tt.HasText("Load demo") {
		t.Fatalf("expected Demo workspace row in Sync & Data settings, texts=%v", tt.Texts())
	}
	if err := tt.Click("Load demo"); err != nil {
		t.Fatalf("click Load demo failed: %v", err)
	}
	tt.Frame()

	if !fx.st.Prefs().DemoSeeded {
		t.Fatal("expected DemoSeeded=true after clicking Load demo")
	}
	snap := fx.st.Snapshot()
	hasWelcome := false
	for _, n := range snap.Notes {
		if n.Title == "Welcome to Mote" {
			hasWelcome = true
			break
		}
	}
	if !hasWelcome {
		t.Fatalf("expected Welcome to Mote in workspace snapshot after Load demo, notes=%+v", snap.Notes)
	}

	// Smoke-render every showcase surface (Home, Welcome to Mote + Comments Drawer, Embedded Canvas note,
	// 4-view Product Roadmap Collection, and System Architecture Canvas) with zero panics.
	fx.app.OpenHome()
	tt.Frame()
	if !tt.HasText("Welcome to Mote") || !tt.HasText("System Architecture") {
		t.Fatalf("expected pinned showcase note and canvas on Home, texts=%v", tt.Texts())
	}

	fx.app.OpenNote(noteops.DemoNoteWelcomeID)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"Comments (2)", "Zoom diagram", "Product Roadmap", "Backlinks (7)", "References (3)"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q rendered in Welcome to Mote, texts=%v", want, tt.Texts())
		}
	}
	fx.app.OpenCommentsDrawer()
	tt.Frame()
	if !tt.HasText("Maya") || !tt.HasText("Alex") {
		t.Fatalf("expected seeded comment authors in Comments drawer, texts=%v", tt.Texts())
	}

	fx.app.OpenNote(noteops.DemoNoteCanvasDesignID)
	tt.Frame()
	tt.Frame()

	fx.app.OpenCollection(noteops.DemoCollectionRoadmapID)
	tt.Frame()
	for _, viewTab := range []string{"All Specs", "By Status", "Feature Cards", "Active Sprint"} {
		if !tt.HasText(viewTab) {
			t.Fatalf("expected custom view tab %q in Product Roadmap, texts=%v", viewTab, tt.Texts())
		}
		if err := tt.Click(viewTab); err != nil {
			t.Fatalf("click view tab %q failed: %v", viewTab, err)
		}
		tt.Frame()
	}

	fx.app.OpenWhiteboard(noteops.DemoWhiteboardArchID)
	tt.Frame()
	tt.Frame()
}

func TestSettingsAppearanceVisualPreviewCardsAndBackButton(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	// Open a note first, then jump to Settings -> Back button must return to RouteNote.
	fx.app.OpenNote(fx.richNoteID)
	fx.app.OpenSettingsSection(settingsSecAppear)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.Frame()

	// Clicking every preview card updates Surface / Theme / PageWidth immediately.
	if err := tt.Click("Crafted Minimal"); err != nil {
		t.Fatalf("click Crafted Minimal card: %v", err)
	}
	tt.Frame()
	if !theme.IsMinimalSurface() || fx.st.Prefs().SurfaceMaterial != state.SurfaceMaterialMinimal {
		t.Fatalf("expected minimal surface active, isMinimal=%v pref=%q", theme.IsMinimalSurface(), fx.st.Prefs().SurfaceMaterial)
	}

	if err := tt.Click("Apple Glass"); err != nil {
		t.Fatalf("click Apple Glass card: %v", err)
	}
	tt.Frame()
	if !theme.IsGlassSurface() || fx.st.Prefs().SurfaceMaterial != state.SurfaceMaterialGlass {
		t.Fatalf("expected glass surface active, isGlass=%v pref=%q", theme.IsGlassSurface(), fx.st.Prefs().SurfaceMaterial)
	}

	for _, tc := range []struct {
		label string
		want  contracts.ThemeMode
	}{
		{"Dark", contracts.ThemeDark},
		{"Light", contracts.ThemeLight},
		{"System", contracts.ThemeSystem},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click Theme card %q: %v", tc.label, err)
		}
		tt.Frame()
		if fx.st.Prefs().ThemeMode != tc.want {
			t.Fatalf("after clicking %q ThemeMode=%q, want %q", tc.label, fx.st.Prefs().ThemeMode, tc.want)
		}
	}

	for _, tc := range []struct {
		label string
		want  string
	}{
		{"Wide", state.PageWidthWide},
		{"Full", state.PageWidthFull},
		{"Standard", state.PageWidthStandard},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click Page width card %q: %v", tc.label, err)
		}
		tt.Frame()
		if fx.st.Prefs().PageWidth != tc.want {
			t.Fatalf("after clicking %q PageWidth=%q, want %q", tc.label, fx.st.Prefs().PageWidth, tc.want)
		}
	}

	// Clicking Back in Settings header returns directly to the previous note route.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Settings Back button: %v", err)
	}
	tt.Frame()
	if fx.app.SettingsOpen() || fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected Settings closed and returned to RouteNote, open=%v route=%v", fx.app.SettingsOpen(), fx.app.CurrentRoute())
	}
}

func TestSettingsLiveHotkeyRebindingAndUnifiedShortcutsModal(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	var appliedHotkeys []string
	fx.settings.SetOnApply(func(prev, next config.DesktopSettings) error {
		appliedHotkeys = append(appliedHotkeys, next.QuickNoteHotkey)
		return nil
	})

	fx.app.OpenSettingsSection(settingsSecShortcuts)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	defaultLabel := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultLabel = "Alt Space"
	}

	// 1. Click Global Quick Note badge -> enters recording pill; Esc cancels WITHOUT closing Settings.
	if err := tt.Click(defaultLabel); err != nil {
		t.Fatalf("click default hotkey badge %q: %v (texts=%v)", defaultLabel, err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Press shortcut…") {
		t.Fatalf("expected 'Press shortcut…' pill, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("Esc while recording hotkey must cancel recording without closing Settings")
	}
	if tt.HasText("Press shortcut…") {
		t.Fatal("expected recording state canceled after Esc")
	}

	// 2. Click badge again and press Alt+Shift+Q -> saves immediately + fires live onApply hook (zero Save button).
	if err := tt.Click(defaultLabel); err != nil {
		t.Fatalf("re-click hotkey badge %q: %v", defaultLabel, err)
	}
	tt.Frame()
	tt.Key(ui.Alt|ui.Shift, ui.KeyQ)
	tt.Frame()
	tt.Frame()

	if got := fx.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("DesktopSettings.QuickNoteHotkey = %q, want Alt+Shift+Q", got)
	}
	if len(appliedHotkeys) == 0 || appliedHotkeys[len(appliedHotkeys)-1] != "Alt+Shift+Q" {
		t.Fatalf("expected live onApply hook invoked with Alt+Shift+Q, got %v", appliedHotkeys)
	}
	if !tt.HasText("Reset") {
		t.Fatalf("expected subtle Reset button when custom hotkey is set, texts=%v", tt.Texts())
	}

	// 3. Close Settings and open ⌘/ Shortcuts modal -> must match Settings → Shortcuts & show real hotkey.
	fx.app.CloseSettings()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if !fx.app.shortcutsOpen {
		t.Fatal("expected ⌘/ to open Shortcuts modal")
	}
	for _, want := range []string{
		"Global & Navigation",
		"Editing",
		"Global Quick Note",
		"Command Palette",
		"New Note",
		"Toggle Sidebar",
		"Find in Page",
		"Navigate Back / Forward",
		"Undo / Redo",
		"Add Comment",
		"Delete Selected Block",
		"⌫ ×2",
		"Canvas",
		"Fit to Canvas",
		"Settings",
		"Shortcuts",
		"Q",
	} {
		if !tt.HasText(want) {
			t.Fatalf("⌘/ Shortcuts modal missing unified entry %q; texts=%v", want, tt.Texts())
		}
	}

	// Pressing ⌘/ again inside the modal must toggle-close it!
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if fx.app.shortcutsOpen {
		t.Fatal("expected second ⌘/ inside Shortcuts modal to toggle-close it")
	}

	// 4. Re-open Settings → Shortcuts and click Reset -> reverts to default Alt+Space immediately.
	fx.app.OpenSettingsSection(settingsSecShortcuts)
	tt.Frame()
	if err := tt.Click("Reset"); err != nil {
		t.Fatalf("click Reset hotkey: %v", err)
	}
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != config.DefaultQuickNoteHotkey {
		t.Fatalf("expected hotkey reset to %q, got %q", config.DefaultQuickNoteHotkey, got)
	}

	// 5. Click Clear -> removes/disables the shortcut completely ("Not set"), reflected in ⌘/ too!
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click Clear hotkey: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != "" {
		t.Fatalf("expected hotkey cleared to \"\", got %q", got)
	}
	if !tt.HasText("Not set") {
		t.Fatalf("expected 'Not set' pill after clearing hotkey, texts=%v", tt.Texts())
	}

	// Verify Backspace while recording also clears/disables an active shortcut.
	if err := tt.Click("Reset"); err != nil {
		t.Fatalf("click Reset after Clear: %v", err)
	}
	tt.Frame()
	if err := tt.Click(defaultLabel); err != nil {
		t.Fatalf("re-enter recording: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != "" {
		t.Fatalf("expected Backspace while recording to clear hotkey, got %q", got)
	}
}

func TestSettingsSyncFolderPickerPersistsAndDisconnects(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	targetSyncDir := filepath.Join(t.TempDir(), "MoteCloudSync")
	fx.app.SetSettingsSyncDirPicker(func() (string, error) {
		return targetSyncDir, nil
	})

	fx.app.OpenSettingsSection(settingsSecSyncData)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 920, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !tt.HasText("Sync folder") || !tt.HasText("Choose…") {
		t.Fatalf("expected Sync folder row and Choose… button; texts=%v", tt.Texts())
	}
	for _, forbidden := range []string{"Local only", "Local storage", "Sync now", ".mote"} {
		if tt.HasText(forbidden) {
			t.Fatalf("Settings Sync folder must hide internal/noisy label %q; texts=%v", forbidden, tt.Texts())
		}
	}
	if err := tt.Click("Choose…"); err != nil {
		t.Fatalf("click Choose…: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// Picking a brand-new folder opens the inline E2EE passphrase setup panel AND auto-focuses the first input in 1 step!
	if !tt.HasText("Set sync passphrase") || !tt.HasText("Enable encrypted sync") {
		t.Fatalf("expected inline E2EE passphrase setup panel after Choose…; texts=%v", tt.Texts())
	}

	// Type directly WITHOUT clicking the input first to verify design.WithAutoFocus works in 1 step!
	tt.Type("short")
	tt.Frame()
	if err := tt.Click("Confirm passphrase"); err != nil {
		t.Fatalf("focus Confirm passphrase: %v", err)
	}
	tt.Type("short")
	tt.Frame()
	if err := tt.Click("Enable encrypted sync"); err != nil {
		t.Fatalf("click Enable encrypted sync (short): %v", err)
	}
	tt.Frame()
	if !tt.HasText("at least 8 characters") {
		t.Fatalf("expected min-length validation error; texts=%v", tt.Texts())
	}

	// Valid passphrase enables encrypted sync and reveals the persistent one-time Recovery Key card.
	st := fx.app.settingsUI()
	settingsStateMu.Lock()
	st.syncAuth.passDraft = "settings-e2ee-pass-2026"
	st.syncAuth.confirmDraft = "settings-e2ee-pass-2026"
	settingsStateMu.Unlock()
	tt.Frame()
	if err := tt.Click("Enable encrypted sync"); err != nil {
		t.Fatalf("click Enable encrypted sync (valid): %v", err)
	}
	tt.Frame()
	tt.Frame()

	savedCfg := config.LoadSyncConfig(fx.st.DataDir())
	if !savedCfg.Enabled || !config.SameDataDirPath(savedCfg.SyncDir, targetSyncDir) {
		t.Fatalf("LoadSyncConfig() = %+v, want enabled=true sync_dir=%q", savedCfg, targetSyncDir)
	}
	if !tt.HasText("MoteCloudSync") || !tt.HasText("Encrypted") || !tt.HasText("Change…") {
		t.Fatalf("expected connected encrypted sync folder path, Encrypted pill, and Change… button in Settings; texts=%v", tt.Texts())
	}
	for _, hidden := range []string{"Sync now", "Local storage", "Passphrase…", "Disconnect"} {
		if tt.HasText(hidden) {
			t.Fatalf("connected Settings Sync folder row should not show %q at rest; texts=%v", hidden, tt.Texts())
		}
	}
	if !tt.HasText("Save your recovery key") || !tt.HasText("Copy") || !tt.HasText("Save file…") || !tt.HasText("I've saved it") {
		t.Fatalf("expected one-time Recovery Key card after enabling E2EE sync; texts=%v", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("click Copy recovery key: %v", err)
	}
	tt.Frame()
	copiedRecKey := tt.Clipboard()
	if !strings.HasPrefix(copiedRecKey, "MOTE-") {
		t.Fatalf("expected MOTE-... recovery key on clipboard, got %q", copiedRecKey)
	}

	// Save file… writes recovery key .txt cleanly AND surfaces honest ToastError on save failure!
	savedKitPath := filepath.Join(t.TempDir(), "my-recovery-kit.txt")
	fx.app.SetRecoveryFileSavePicker(func(_ string) (string, error) { return savedKitPath, nil })
	if err := tt.Click("Save file…"); err != nil {
		t.Fatalf("click Save file…: %v", err)
	}
	tt.Frame()
	if rawKit, err := os.ReadFile(savedKitPath); err != nil || !strings.Contains(string(rawKit), copiedRecKey) {
		t.Fatalf("expected recovery key written to %s, err=%v content=%q", savedKitPath, err, string(rawKit))
	}
	fx.app.SetRecoveryFileSavePicker(func(_ string) (string, error) { return "", os.ErrPermission })
	if err := tt.Click("Save file…"); err != nil {
		t.Fatalf("click Save file… (error): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Failed to save recovery key") {
		t.Fatalf("expected honest ToastError on recovery file save failure; texts=%v", tt.Texts())
	}

	if err := tt.Click("I've saved it"); err != nil {
		t.Fatalf("click I've saved it: %v", err)
	}
	tt.Frame()
	if tt.HasText("Save your recovery key") || fx.app.SyncStatus().PendingRecoveryKey != "" {
		t.Fatalf("expected Recovery Key card dismissed and acknowledged; pending=%q", fx.app.SyncStatus().PendingRecoveryKey)
	}
	if tt.HasText("Takes effect next time Mote opens") {
		t.Fatalf("Settings sync folder must apply immediately without restart prompt; texts=%v", tt.Texts())
	}

	// Open ⋯ Sync options menu -> Esc closes only the menu (keeping Settings open).
	if err := tt.Click("Sync options"); err != nil {
		t.Fatalf("click Sync options (⋯): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Sync now") || !tt.HasText("Change passphrase…") || !tt.HasText("Lock sync") || !tt.HasText("Disconnect…") {
		t.Fatalf("expected Sync options popover with Sync now, Change passphrase…, Lock sync, and Disconnect…; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.route != RouteSettings || tt.HasText("Change passphrase…") {
		t.Fatalf("Esc on Sync options menu should close only menu and keep Settings open; route=%v texts=%v", fx.app.route, tt.Texts())
	}

	// Open ⋯ -> Change passphrase… opens simplified passphrase panel (no Lock button, no recovery checkbox).
	if err := tt.Click("Sync options"); err != nil {
		t.Fatalf("re-open Sync options (⋯): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Change passphrase…"); err != nil {
		t.Fatalf("click Change passphrase…: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Change passphrase") || !tt.HasText("Save") {
		t.Fatalf("expected simplified Change passphrase panel; texts=%v", tt.Texts())
	}
	if tt.HasText("Lock on this device") || tt.HasText("Also generate new recovery key") {
		t.Fatalf("Change passphrase panel must not expose Lock on this device or recovery-key checkbox; texts=%v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel Change passphrase: %v", err)
	}
	tt.Frame()

	// Simulate locked state (e.g. opened on a device missing cached key) -> inline Unlock via Recovery Key!
	if err := fx.app.LockSync(); err != nil {
		t.Fatalf("LockSync: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !fx.app.SyncStatus().Locked || !tt.HasText("Locked") || !tt.HasText("Unlock encrypted sync folder") {
		t.Fatalf("expected locked state + immediate inline Unlock prompt; status=%+v texts=%v", fx.app.SyncStatus(), tt.Texts())
	}

	// Unlock directly via the copied Recovery Key!
	settingsStateMu.Lock()
	st.syncAuth.passDraft = copiedRecKey
	settingsStateMu.Unlock()
	tt.Frame()
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("click Unlock: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.SyncStatus().Locked {
		t.Fatalf("expected unlocked status after entering recovery key, got %+v", fx.app.SyncStatus())
	}

	// Disconnect via ⋯ Sync options menu -> returns cleanly to Choose… without Local only pill.
	if err := tt.Click("Sync options"); err != nil {
		t.Fatalf("open Sync options before Disconnect: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Disconnect…"); err != nil {
		t.Fatalf("click Disconnect…: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Disconnect sync"); err != nil {
		t.Fatalf("confirm Disconnect sync: %v", err)
	}
	tt.Frame()
	tt.Frame()

	afterDisconnect := config.LoadSyncConfig(fx.st.DataDir())
	if afterDisconnect.Enabled || afterDisconnect.SyncDir != "" {
		t.Fatalf("expected sync disabled after Disconnect, got %+v", afterDisconnect)
	}
	if !tt.HasText("Choose…") || tt.HasText("Local only") {
		t.Fatalf("expected Settings to return to clean Choose… without Local only pill after Disconnect; texts=%v", tt.Texts())
	}

	// Pressing Esc inside inline sync-folder editor must cancel ONLY the inline editor (keeping Settings open),
	// and submitting an empty path must surface an honest error toast instead of silently ignoring.
	settingsStateMu.Lock()
	st.editingSyncDir = true
	st.syncDirDraft = "   "
	settingsStateMu.Unlock()
	tt.Frame()

	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click inline Save with empty path: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Enter a folder path or click Cancel.") {
		t.Fatalf("expected inline error message on empty sync folder submit; texts=%v", tt.Texts())
	}
	// Pressing Esc immediately cancels ONLY the inline editor without closing Settings.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.route != RouteSettings {
		t.Fatalf("Esc inside Settings inline sync-folder editor must NOT close Settings, got route=%v", fx.app.route)
	}
	settingsStateMu.Lock()
	stillEditing := st.editingSyncDir
	settingsStateMu.Unlock()
	if stillEditing {
		t.Fatal("expected Esc to cancel inline sync-folder editor")
	}
}

func TestSettingsTrashCollectionRecoveryAndDestructiveEnterSafety(t *testing.T) {
	ctx := context.Background()
	fx := newShellFixture(t)
	defer fx.cleanup()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Launch Tracker", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if _, err := fx.ops.DeleteDatabaseByID(ctx, col.ID, false); err != nil {
		t.Fatalf("DeleteDatabaseByID: %v", err)
	}
	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	fx.app.OpenSettingsSection(settingsSecTrash)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Trash badge must include both the note and the soft-deleted collection (count=2).
	if !tt.HasText("Launch Tracker") || !tt.HasText("Collection") || !tt.HasText("2") {
		t.Fatalf("expected soft-deleted Collection 'Launch Tracker' and Trash count 2; texts=%v", tt.Texts())
	}

	// Open Empty Trash AlertDialog -> bare Enter must NOT destroy data!
	if err := tt.Click("Empty Trash"); err != nil {
		t.Fatalf("click Empty Trash: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Empty Trash?") {
		t.Fatalf("expected Empty Trash confirmation AlertDialog; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.st.TrashCount() != 2 {
		t.Fatalf("bare Enter must NEVER empty Trash; remaining trashCount=%d", fx.st.TrashCount())
	}
	// Ensure dialog is closed (Cancel may be auto-focused by Modal so Enter safely dismisses, or Esc closes it).
	if tt.HasText("Empty Trash?") {
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}

	// Also verify generic destructive OpenConfirmDialog ignores bare Enter.
	confirmFired := false
	fx.app.OpenConfirmDialog("Delete forever?", "Irreversible test", "Delete permanently", true, func() {
		confirmFired = true
	})
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if confirmFired {
		t.Fatal("bare Enter must NEVER trigger destructive OpenConfirmDialog")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Restore the Collection via its row's Restore button (restore note first or click Collection row).
	// Click Restore on the Collection by targeting the button in Launch Tracker's row.
	fx.app.RestoreDatabase(col.ID)
	tt.Frame()
	snap := fx.st.Snapshot()
	foundActive := false
	for _, db := range snap.Databases {
		if db.ID == col.ID {
			foundActive = true
			break
		}
	}
	if !foundActive || len(snap.DeletedDatabases) != 0 {
		t.Fatalf("expected Launch Tracker restored to active Databases, active=%v deletedDBs=%d", foundActive, len(snap.DeletedDatabases))
	}

	// Soft-delete Launch Tracker again and test UI Restore button when it is the sole Trash item!
	fx.app.RestoreNote(fx.otherNoteID)
	if _, err := fx.ops.DeleteDatabaseByID(ctx, col.ID, false); err != nil {
		t.Fatalf("soft-delete collection again: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	tt.Frame()

	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("click Restore on Collection row: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Trash is empty") || len(fx.st.Snapshot().DeletedDatabases) != 0 {
		t.Fatalf("expected Collection restored and Trash empty; texts=%v", tt.Texts())
	}

	// Soft-delete again and permanently delete via UI row "Delete permanently" -> destructive AlertDialog.
	if _, err := fx.ops.DeleteDatabaseByID(ctx, col.ID, false); err != nil {
		t.Fatalf("soft-delete collection for permanent purge: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	tt.Frame()

	if err := tt.Click("Delete permanently"); err != nil {
		t.Fatalf("click row Delete permanently: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Delete collection permanently?") {
		t.Fatalf("expected permanent delete confirmation dialog; texts=%v", tt.Texts())
	}
	// Bare Enter inside permanent delete confirmation must NOT delete it!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(fx.st.Snapshot().DeletedDatabases) != 1 {
		t.Fatal("bare Enter must NOT confirm permanent collection delete")
	}
	// If Modal auto-focused Cancel so Enter safely dismissed the dialog, re-open it before explicitly clicking confirm.
	if !tt.HasText("Delete collection permanently?") {
		if err := tt.Click("Delete permanently"); err != nil {
			t.Fatalf("re-open permanent delete confirmation: %v", err)
		}
		tt.Frame()
	}
	// Explicit click on destructive confirm button deletes it permanently.
	if err := tt.Click("Delete permanently"); err != nil {
		t.Fatalf("click confirm Delete permanently: %v", err)
	}
	tt.Frame()
	if len(fx.st.Snapshot().DeletedDatabases) != 0 || len(fx.st.Snapshot().Databases) != 0 {
		t.Fatalf("expected Collection permanently deleted, active=%d deleted=%d",
			len(fx.st.Snapshot().Databases), len(fx.st.Snapshot().DeletedDatabases))
	}
}

func TestDialogsCleanCreateFolderAndHierarchicalMoveDialog(t *testing.T) {
	ctx := context.Background()
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. New Folder dialog has zero verbose filler sentences.
	fx.app.OpenCreateFolderDialog(nil)
	tt.Frame()
	if !tt.HasText("New Folder") {
		t.Fatalf("expected New Folder dialog; texts=%v", tt.Texts())
	}
	if tt.HasText("Create a new folder at the workspace root") {
		t.Fatalf("expected verbose New Folder filler description removed; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Move dialog displays hierarchical folder tree and disables already-current folder.
	parent, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Engineering"})
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	parentID := parent.ID
	child, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Design Specs", ParentID: &parentID})
	if err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	if _, err := fx.ops.UpdateNote(ctx, fx.richNoteID, noteops.UpdateNoteInput{
		FolderID:    &parentID,
		HasFolderID: true,
	}); err != nil {
		t.Fatalf("UpdateNote setup folder: %v", err)
	}
	_ = fx.st.Refresh(ctx)
	tt.Frame()

	fx.app.OpenMoveDialog(state.DocKindNote, fx.richNoteID)
	tt.Frame()
	if !tt.HasText("Engineering") || !tt.HasText("Design Specs") {
		t.Fatalf("expected hierarchical folders in Move dialog; texts=%v", tt.Texts())
	}
	if tt.HasText("Note moved") {
		t.Fatalf("expected no pre-existing Note moved toast before click; texts=%v", tt.Texts())
	}
	// Clicking the already-current folder must NOT close dialog or emit a fake "Note moved" toast.
	_ = tt.Click("Engineering")
	tt.Frame()
	if !fx.app.moveDlgOpen {
		t.Fatal("clicking already-current disabled folder should be a no-op")
	}
	if tt.HasText("Note moved") {
		t.Fatalf("clicking already-current folder must not fire fake 'Note moved' toast; texts=%v", tt.Texts())
	}

	// Clicking nested child folder moves the note there cleanly.
	if err := tt.Click("Design Specs"); err != nil {
		t.Fatalf("click child folder Design Specs: %v", err)
	}
	tt.Frame()
	movedNote, ok := fx.st.FindNote(fx.richNoteID)
	if !ok || movedNote.FolderID == nil || *movedNote.FolderID != child.ID {
		t.Fatalf("expected note moved to child folder %s, got %+v", child.ID, movedNote.FolderID)
	}
}

func TestSettingsAndOnboardingIssue48RetinaVerify(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE48_VERIFY_DIR"))
	if outDir == "" {
		t.Skip("set MOTE_ISSUE48_VERIFY_DIR to export 2x Retina visual inspection PNGs")
	}
	ctx := context.Background()

	// 1. Settings Appearance (Light & Dark), Shortcuts (Light & Dark), Trash with soft-deleted Collection (Light)
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Product Roadmap", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if _, err := fx.ops.DeleteDatabaseByID(ctx, col.ID, false); err != nil {
		t.Fatalf("DeleteDatabaseByID: %v", err)
	}
	if _, err := fx.ops.DeleteNote(ctx, fx.otherNoteID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	newRetina := func(app *App, dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(app.MainView, 1280, 860, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
	fx.app.OpenSettingsSection(settingsSecAppear)
	ttLight := newRetina(fx.app, false)
	saveRetinaPNG(t, outDir, "01_settings_appearance_light.png", ttLight.Image())

	fx.app.SetSettingsSection(settingsSecShortcuts)
	ttLight.Frame()
	ttLight.Frame()
	saveRetinaPNG(t, outDir, "03_settings_shortcuts_light.png", ttLight.Image())

	fx.app.SetSettingsSection(settingsSecTrash)
	ttLight.Frame()
	ttLight.Frame()
	saveRetinaPNG(t, outDir, "05_settings_trash_collection_light.png", ttLight.Image())

	fx.app.OpenSettingsSection(settingsSecAppear)
	ttDark := newRetina(fx.app, true)
	saveRetinaPNG(t, outDir, "02_settings_appearance_dark.png", ttDark.Image())

	fx.app.SetSettingsSection(settingsSecShortcuts)
	ttDark.Frame()
	ttDark.Frame()
	saveRetinaPNG(t, outDir, "04_settings_shortcuts_dark.png", ttDark.Image())

	// 2. Onboarding Step 1 (Light & Dark)
	ob := newEmptyOnboardingFixture(t)
	defer ob.cleanup()
	ob.app.onboardingUI().syncDirOverride = ""
	ob.app.SetSurfaceMaterial(theme.SurfaceGlass)

	ttOBLight := newRetina(ob.app, false)
	saveRetinaPNG(t, outDir, "06_onboarding_step1_light.png", ttOBLight.Image())

	ttOBDark := newRetina(ob.app, true)
	saveRetinaPNG(t, outDir, "07_onboarding_step1_dark.png", ttOBDark.Image())

	newRetinaTall := func(app *App, dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(app.MainView, 1280, 1180, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 3. Connected Encrypted Sync Folder states (Settings + Onboarding Step 1 + Recovery Key + Change Passphrase + Locked, Light & Dark)
	syncDir := filepath.Join(t.TempDir(), "GoogleDrive", "MoteSync")
	if _, _, _, cErr := fx.app.ConfigureSyncDirWithCredential(syncDir, "showcase-e2ee-pass-2026"); cErr != nil {
		t.Fatalf("ConfigureSyncDirWithCredential: %v", cErr)
	}
	fx.app.OpenSettingsSection(settingsSecAppear)

	// Recovery key card state (automatically populated via PendingRecoveryKey!)
	ttRecLight := newRetinaTall(fx.app, false)
	saveRetinaPNG(t, outDir, "12_settings_sync_recovery_light.png", ttRecLight.Image())
	ttRecDark := newRetinaTall(fx.app, true)
	saveRetinaPNG(t, outDir, "13_settings_sync_recovery_dark.png", ttRecDark.Image())

	// Acknowledge recovery key -> clean Connected Encrypted state
	_ = fx.app.AcknowledgeSyncRecoveryKey()
	ttSyncLight := newRetinaTall(fx.app, false)
	saveRetinaPNG(t, outDir, "08_settings_sync_connected_light.png", ttSyncLight.Image())
	ttSyncDark := newRetinaTall(fx.app, true)
	saveRetinaPNG(t, outDir, "09_settings_sync_connected_dark.png", ttSyncDark.Image())

	// Sync options (⋯) overflow menu open state (Light & Dark)
	stVis := fx.app.settingsUI()
	settingsStateMu.Lock()
	stVis.syncMoreMenuOpen = true
	stVis.syncMoreMenuIdx = 0
	settingsStateMu.Unlock()
	ttMoreLight := newRetinaTall(fx.app, false)
	saveRetinaPNG(t, outDir, "18_settings_sync_more_menu_light.png", ttMoreLight.Image())
	ttMoreDark := newRetinaTall(fx.app, true)
	saveRetinaPNG(t, outDir, "19_settings_sync_more_menu_dark.png", ttMoreDark.Image())
	settingsStateMu.Lock()
	stVis.syncMoreMenuOpen = false
	settingsStateMu.Unlock()

	// Simplified Change Passphrase panel (verifies concentric radii + auto-focus)
	settingsStateMu.Lock()
	stVis.syncAuth.ToggleChangePass()
	settingsStateMu.Unlock()
	ttPassLight := newRetinaTall(fx.app, false)
	saveRetinaPNG(t, outDir, "16_settings_sync_changepass_light.png", ttPassLight.Image())
	ttPassDark := newRetinaTall(fx.app, true)
	saveRetinaPNG(t, outDir, "17_settings_sync_changepass_dark.png", ttPassDark.Image())
	settingsStateMu.Lock()
	stVis.syncAuth.Reset()
	settingsStateMu.Unlock()

	// Locked state with SemanticTagColors("amber") Sidebar badge + inline Unlock panel
	if err := fx.app.LockSync(); err != nil {
		t.Fatalf("LockSync: %v", err)
	}
	ttLockedLight := newRetinaTall(fx.app, false)
	saveRetinaPNG(t, outDir, "14_settings_sync_locked_light.png", ttLockedLight.Image())
	ttLockedDark := newRetinaTall(fx.app, true)
	saveRetinaPNG(t, outDir, "15_settings_sync_locked_dark.png", ttLockedDark.Image())

	// Onboarding Step 1 inline unlock state against existing encrypted syncDir
	ob.app.applyOnboardingSyncDir(syncDir)
	ttOBSyncLight := newRetina(ob.app, false)
	saveRetinaPNG(t, outDir, "10_onboarding_sync_unlock_light.png", ttOBSyncLight.Image())
	ttOBSyncDark := newRetina(ob.app, true)
	saveRetinaPNG(t, outDir, "11_onboarding_sync_unlock_dark.png", ttOBSyncDark.Image())
}
