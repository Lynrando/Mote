package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestSettingsThreeSpecTabsRenderLightAndDark(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	// Put one note in Trash so Trash renders an active restorable item.
	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	fx.app.OpenSettings()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Default Settings tab is Appearance (1:1 to approved prototype).
	if fx.app.SettingsSection() != settingsSecAppear {
		t.Fatalf("expected default Settings section %q, got %q", settingsSecAppear, fx.app.SettingsSection())
	}

	// Main workspace sidebar remains visible inside the unified two-island shell (no separate "← Back" sidebar!).
	if !tt.HasText("Workspace") || !tt.HasText("Home") {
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
			key:       settingsSecShortcuts,
			label:     "Shortcuts",
			mustTexts: []string{"Navigation & Editing", "Global Quick Note", "Command Search", "Find in Page", "Toggle Sidebar", "Delete Selected Block"},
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
