package shell

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestSettingsAllSixTabsRenderLightAndDark(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Put one note in Trash so the Trash badge renders on the sidebar nav row too.
	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	fx.app.OpenSettings()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	tabs := []struct {
		key       string
		navLabel  string
		mustTexts []string
	}{
		{
			key:       settingsSecGeneral,
			navLabel:  "通用",
			mustTexts: []string{"语言与启动", "界面语言", "启动时打开", "快捷新建默认类型", "编辑与桌面", "退格键回到标题", "自动下载网络图片", "关闭窗口时隐藏到托盘"},
		},
		{
			key:       settingsSecAppear,
			navLabel:  "外观",
			mustTexts: []string{"主题与窗口", "外观模式", "不透明窗口背景", "排版与画布", "界面字号", "正文页宽"},
		},
		{
			key:       settingsSecShortcuts,
			navLabel:  "快捷键",
			mustTexts: []string{"全局快捷键", "随手记", "应用快捷键速查", "全局搜索", "新建文档", "切换侧边栏", "打开设置", "立即保存", "文内查找", "切换浅色 / 深色", "Notion 风格斜杠菜单", "插入双链"},
		},
		{
			key:       settingsSecLibrary,
			navLabel:  "文档库",
			mustTexts: []string{"本地数据与 CLI/MCP", "数据目录", "离线直连说明", "导入与备份", "导入 Markdown 文件或文件夹", "导出全库为 ZIP 备份", "内容模板"},
		},
		{
			key:       settingsSecTrash,
			navLabel:  "回收站",
			mustTexts: []string{"清空回收站", "GPU 渲染引擎说明", "恢复", "永久删除"},
		},
		{
			key:       settingsSecAbout,
			navLabel:  "关于",
			mustTexts: []string{"Mote", "SQLite WAL", "Zero-WebView", "CLI & MCP", "重新查看首次引导"},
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
			if err := tt.Click(tab.navLabel); err != nil {
				t.Fatalf("[%s] click sidebar nav %q failed: %v", m.name, tab.navLabel, err)
			}
			tt.Frame()
			tt.Frame()

			if fx.app.SettingsSection() != tab.key {
				t.Fatalf("[%s] expected section %q, got %q", m.name, tab.key, fx.app.SettingsSection())
			}
			if !tt.HasText("设置") || !tt.HasText("返回") {
				t.Fatalf("[%s/%s] expected sidebar heading '设置' and footer '返回', texts=%v", m.name, tab.key, tt.Texts())
			}
			for _, want := range tab.mustTexts {
				if !tt.HasText(want) {
					t.Fatalf("[%s/%s] missing expected text %q (texts=%v)", m.name, tab.key, want, tt.Texts())
				}
			}
			if tab.key == settingsSecAppear {
				// Enforce unified single Quiet theme — zero Craft/Feishu/Notion/Obsidian theme selector!
				for _, forbidden := range []string{"飞书舒朗", "Craft 精致", "Notion", "Obsidian"} {
					if tt.HasText(forbidden) {
						t.Fatalf("[%s/appearance] unexpected legacy 4-theme option %q found", m.name, forbidden)
					}
				}
			}
		}
	}

	// Bottom "返回" row exits Settings cleanly back to workspace.
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("click bottom 返回 failed: %v", err)
	}
	tt.Frame()
	if fx.app.SettingsOpen() {
		t.Fatal("expected clicking bottom '返回' to close Settings")
	}
}

func TestSettingsGeneralPersistedControls(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenSettingsSection(settingsSecGeneral)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Language SelectField -> Popover.Menu -> Esc closes dropdown WITHOUT closing Settings
	if err := tt.Click("界面语言：简体中文"); err != nil {
		t.Fatalf("click language select trigger failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("English") {
		t.Fatalf("expected language popover to show 'English', texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Esc while dropdown is open to close dropdown ONLY, not exit Settings")
	}

	// Reopen and pick English -> persists UIPrefs.Language
	if err := tt.Click("界面语言：简体中文"); err != nil {
		t.Fatalf("reopen language select failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("English"); err != nil {
		t.Fatalf("select 'English' failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().Language; got != "en-US" {
		t.Fatalf("expected Language='en-US', got %q", got)
	}

	// 2. Startup Segmented: "上次文档"
	if err := tt.Click("上次文档"); err != nil {
		t.Fatalf("click 上次文档 failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().StartupOpen; got != state.StartupOpenLast {
		t.Fatalf("expected StartupOpen='last', got %q", got)
	}

	// 3. Quick-create default SelectField -> Popover.Menu -> "白板"
	if err := tt.Click("快捷新建默认类型：记住上次"); err != nil {
		t.Fatalf("click quick-create select trigger failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("白板"); err != nil {
		t.Fatalf("select '白板' failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().QuickCreateDefault; got != state.QuickCreateWhiteboard {
		t.Fatalf("expected QuickCreateDefault='whiteboard', got %q", got)
	}

	// 4. Switches: BackspaceToTitle (UIPrefs), AutoLocalizeImages & HideOnClose (DesktopSettings)
	if err := tt.Click("切换退格键回到标题"); err != nil {
		t.Fatalf("click BackspaceToTitle switch failed: %v", err)
	}
	tt.Frame()
	if fx.st.Prefs().BackspaceToTitle {
		t.Fatal("expected BackspaceToTitle to toggle false")
	}

	if err := tt.Click("切换自动下载网络图片"); err != nil {
		t.Fatalf("click AutoLocalizeImages switch failed: %v", err)
	}
	tt.Frame()
	if fx.settings.Get().AutoLocalizeImages {
		t.Fatal("expected AutoLocalizeImages to toggle false in DesktopSettingsStore")
	}

	if err := tt.Click("切换关闭窗口时隐藏到托盘"); err != nil {
		t.Fatalf("click HideOnClose switch failed: %v", err)
	}
	tt.Frame()
	if fx.settings.Get().HideOnClose {
		t.Fatal("expected HideOnClose to toggle false in DesktopSettingsStore")
	}

	// Verify disk persistence by reloading UIPrefs from DataDir
	reloaded := state.LoadUIPrefs(fx.st.DataDir())
	if reloaded.Language != "en-US" ||
		reloaded.StartupOpen != state.StartupOpenLast ||
		reloaded.QuickCreateDefault != state.QuickCreateWhiteboard ||
		reloaded.BackspaceToTitle {
		t.Fatalf("expected disk UIPrefs to match saved General settings, got %+v", reloaded)
	}
}

func TestSettingsAppearanceThemeOpaqueFontAndPageWidthPersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Reset theme globals after test so other tests start clean.
	defer func() {
		theme.SetDark(false)
		theme.SetOpaqueWindow(false)
		theme.SetUIFontScale("")
	}()

	fx.app.OpenSettingsSection(settingsSecAppear)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Live Dark / Light switching
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click 深色 failed: %v", err)
	}
	tt.Frame()
	if !theme.Dark() || fx.st.Prefs().ThemeMode != contracts.ThemeDark {
		t.Fatalf("expected dark mode active & persisted, dark=%v mode=%q", theme.Dark(), fx.st.Prefs().ThemeMode)
	}

	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("click 浅色 failed: %v", err)
	}
	tt.Frame()
	if theme.Dark() || fx.st.Prefs().ThemeMode != contracts.ThemeLight {
		t.Fatalf("expected light mode active & persisted, dark=%v mode=%q", theme.Dark(), fx.st.Prefs().ThemeMode)
	}

	// 2. OpaqueWindow switch
	if err := tt.Click("切换不透明窗口背景"); err != nil {
		t.Fatalf("click 不透明窗口背景 switch failed: %v", err)
	}
	tt.Frame()
	if !fx.st.Prefs().OpaqueWindow || !theme.OpaqueWindow() {
		t.Fatalf("expected OpaqueWindow=true, pref=%v theme=%v", fx.st.Prefs().OpaqueWindow, theme.OpaqueWindow())
	}

	// 3. UIFontScale: 小 -> 大
	if err := tt.Click("小"); err != nil {
		t.Fatalf("click 界面字号 '小' failed: %v", err)
	}
	tt.Frame()
	if fx.st.Prefs().UIFontScale != state.UIFontScaleSmall || theme.UIFont() != 12 {
		t.Fatalf("expected UIFontScale='small' (12pt), got scale=%q font=%v", fx.st.Prefs().UIFontScale, theme.UIFont())
	}

	if err := tt.Click("大"); err != nil {
		t.Fatalf("click 界面字号 '大' failed: %v", err)
	}
	tt.Frame()
	if fx.st.Prefs().UIFontScale != state.UIFontScaleLarge || theme.UIFont() != 15 {
		t.Fatalf("expected UIFontScale='large' (15pt), got scale=%q font=%v", fx.st.Prefs().UIFontScale, theme.UIFont())
	}

	// 4. PageWidth: 宽屏 -> 满宽
	if err := tt.Click("宽屏"); err != nil {
		t.Fatalf("click 正文页宽 '宽屏' failed: %v", err)
	}
	tt.Frame()
	if fx.st.Prefs().PageWidth != state.PageWidthWide || fx.st.Prefs().PaperWidth != contracts.WidthWide {
		t.Fatalf("expected PageWidth='wide', got %q (paper=%d)", fx.st.Prefs().PageWidth, fx.st.Prefs().PaperWidth)
	}

	if err := tt.Click("满宽"); err != nil {
		t.Fatalf("click 正文页宽 '满宽' failed: %v", err)
	}
	tt.Frame()
	if fx.st.Prefs().PageWidth != state.PageWidthFull {
		t.Fatalf("expected PageWidth='full', got %q", fx.st.Prefs().PageWidth)
	}

	// Reload from disk to verify persistence
	reloaded := state.LoadUIPrefs(fx.st.DataDir())
	if !reloaded.OpaqueWindow || reloaded.UIFontScale != state.UIFontScaleLarge || reloaded.PageWidth != state.PageWidthFull {
		t.Fatalf("expected persisted Appearance prefs on disk, got %+v", reloaded)
	}
}

func TestSettingsShortcutsInteractiveRecorderAndEscGuard(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenSettingsSection(settingsSecShortcuts)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Default hotkey is Alt+Space -> shows Space cap
	if !tt.HasText("Space") {
		t.Fatalf("expected default hotkey cap 'Space', texts=%v", tt.Texts())
	}

	// 1. Click recorder -> enters recording mode
	if err := tt.Click("随手记快捷键"); err != nil {
		t.Fatalf("click hotkey recorder failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("按下新的组合键…") {
		t.Fatalf("expected recording prompt '按下新的组合键…', texts=%v", tt.Texts())
	}

	// 2. Press Esc while recording -> cancels recording WITHOUT exiting Settings!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Esc during hotkey recording NOT to close Settings")
	}
	if tt.HasText("按下新的组合键…") {
		t.Fatal("expected Esc to exit hotkey recording mode")
	}

	// 3. Re-enter recording -> test conflict rejection (Cmd+K)
	if err := tt.Click("随手记快捷键"); err != nil {
		t.Fatalf("re-click hotkey recorder failed: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if fx.settings.Get().QuickNoteHotkey != config.DefaultQuickNoteHotkey {
		t.Fatalf("expected conflicting Cmd+K to be rejected, got %q", fx.settings.Get().QuickNoteHotkey)
	}
	if !tt.HasText("冲突") {
		t.Fatalf("expected inline conflict message, texts=%v", tt.Texts())
	}

	// 4. Press valid non-conflicting combo Alt+Shift+N -> saves to DesktopSettingsStore
	tt.Key(ui.Alt|ui.Shift, ui.KeyN)
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != "Alt+Shift+N" {
		t.Fatalf("expected persisted hotkey 'Alt+Shift+N', got %q", got)
	}
	if tt.HasText("按下新的组合键…") {
		t.Fatal("expected recorder to exit recording mode after valid capture")
	}

	// 5. Click Reset ("重置") -> restores DefaultQuickNoteHotkey ("Alt+Space")
	if err := tt.Click("重置"); err != nil {
		t.Fatalf("click hotkey reset failed: %v", err)
	}
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != config.DefaultQuickNoteHotkey {
		t.Fatalf("expected reset hotkey %q, got %q", config.DefaultQuickNoteHotkey, got)
	}
}

func TestSettingsLibraryImportExportAndTemplates(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenSettingsSection(settingsSecLibrary)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 1400, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Copy DataDir path -> success toast
	if !tt.HasText(fx.st.DataDir()) {
		t.Fatalf("expected DataDir %q to be displayed in Library tab", fx.st.DataDir())
	}
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("click 复制路径 failed: %v", err)
	}
	tt.Frame()
	if fx.app.Toaster().Count() == 0 {
		t.Fatal("expected success toast after copying DataDir")
	}
	for fx.app.Toaster().DismissFront() {
	}

	// 2. Import Markdown file via button
	fx.app.SetOpenImportFilesFunc(func() ([]ImportFile, error) {
		return []ImportFile{
			{Name: "settings-imported.md", Data: []byte("# 设置导入测试\n\n来自设置页导入。")},
		}, nil
	})
	if err := tt.Click("导入文件"); err != nil {
		t.Fatalf("click 导入文件 failed: %v", err)
	}
	waitUntil(t, 2*time.Second, "imported markdown note to appear in workspace", func() bool {
		for _, n := range fx.st.Snapshot().Notes {
			if strings.Contains(n.Title, "设置导入测试") || strings.Contains(n.Title, "settings-imported") {
				return true
			}
		}
		return false
	})

	// 3. Import Markdown directory via button
	srcDir := t.TempDir()
	subDir := filepath.Join(srcDir, "导入目录")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir srcDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "dir-note.md"), []byte("# 目录导入笔记\n\n内容正文"), 0o644); err != nil {
		t.Fatalf("write dir-note.md: %v", err)
	}
	fx.app.SetOpenImportDirFunc(func() (string, error) { return srcDir, nil })
	if err := tt.Click("导入文件夹"); err != nil {
		t.Fatalf("click 导入文件夹 failed: %v", err)
	}
	waitUntil(t, 2*time.Second, "directory imported note to appear in workspace", func() bool {
		for _, n := range fx.st.Snapshot().Notes {
			if strings.Contains(n.Title, "目录导入笔记") || strings.Contains(n.Title, "dir-note") {
				return true
			}
		}
		return false
	})

	// 4. Export full workspace ZIP via button
	var exportedName string
	var exportedBytes []byte
	fx.app.SetSaveFileFunc(func(defaultName string, data []byte, _ string, _ []string) (string, error) {
		exportedName = defaultName
		exportedBytes = append([]byte(nil), data...)
		return filepath.Join(t.TempDir(), defaultName), nil
	})
	if err := tt.Click("导出 ZIP"); err != nil {
		t.Fatalf("click 导出 ZIP failed: %v", err)
	}
	tt.Frame()
	if !strings.HasSuffix(exportedName, ".zip") || len(exportedBytes) == 0 {
		t.Fatalf("expected non-empty .zip export, name=%q bytes=%d", exportedName, len(exportedBytes))
	}
	zr, err := zip.NewReader(bytes.NewReader(exportedBytes), int64(len(exportedBytes)))
	if err != nil || len(zr.File) == 0 {
		t.Fatalf("expected valid non-empty zip archive, err=%v files=%d", err, len(zr.File))
	}

	// 5. Create & Delete template
	if err := tt.Click("新建模板"); err != nil {
		t.Fatalf("click 新建模板 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("新建内容模板") {
		t.Fatalf("expected template create dialog, texts=%v", tt.Texts())
	}
	// Esc closes template dialog without leaving Settings
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() || tt.HasText("新建内容模板") {
		t.Fatal("expected Esc to close template dialog while staying in Settings")
	}

	// Reopen, fill template draft, create it
	if err := tt.Click("新建模板"); err != nil {
		t.Fatalf("re-click 新建模板 failed: %v", err)
	}
	tt.Frame()
	st := fx.app.settingsUI()
	st.tplNameDraft = "每日复盘模板"
	st.tplDescDraft = "记录每日总结与明日计划"
	st.tplContentDraft = "## {{date}} 复盘\n\n- 今日完成："
	tt.Frame()
	if err := tt.Click("创建模板"); err != nil {
		t.Fatalf("click 创建模板 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("每日复盘模板") {
		t.Fatalf("expected created template '每日复盘模板' in Library list, texts=%v", tt.Texts())
	}

	// Delete the newly created template specifically via its accessible row button
	if err := tt.Click("删除模板：每日复盘模板"); err != nil {
		t.Fatalf("click 删除模板：每日复盘模板 failed: %v", err)
	}
	tt.Frame()
	// Verify deleted from snapshot (and advance past toast fade-out before asserting UI absence)
	for _, tpl := range fx.st.Snapshot().Templates {
		if tpl.DeletedAt == nil && tpl.Name == "每日复盘模板" {
			t.Fatal("expected deleted template '每日复盘模板' to be removed from active templates")
		}
	}
	for fx.app.Toaster().DismissFront() {
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.HasText("每日复盘模板") {
		t.Fatalf("expected deleted template '每日复盘模板' to disappear from list, texts=%v", tt.Texts())
	}
}

func TestSettingsTrashRestoreEmptyAlertDialogAndReplayOnboarding(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Move a note AND a standalone whiteboard to Trash
	fx.app.DeleteNoteToTrash(fx.otherNoteID)
	fx.app.DeleteWhiteboardToTrash(fx.standaloneWBID)
	for fx.app.Toaster().DismissFront() {
	}

	if fx.st.TrashCount() != 2 {
		t.Fatalf("expected TrashCount=2, got %d", fx.st.TrashCount())
	}

	fx.app.OpenSettingsSection(settingsSecTrash)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Both deleted note and whiteboard must appear in unified Trash list, plus Trash badge "2".
	if !tt.HasText("GPU 渲染引擎说明") || !tt.HasText("系统架构白板") || !tt.HasText("2") {
		t.Fatalf("expected deleted note, whiteboard, and badge '2' in Trash tab, texts=%v", tt.Texts())
	}

	// Restore the first item (clicking "恢复" restores the top deleted item)
	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("click 恢复 failed: %v", err)
	}
	tt.Frame()
	if fx.st.TrashCount() != 1 {
		t.Fatalf("expected TrashCount=1 after restoring one item, got %d", fx.st.TrashCount())
	}

	// Open Empty Trash AlertDialog confirmation
	if err := tt.Click("清空回收站"); err != nil {
		t.Fatalf("click 清空回收站 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认清空回收站？") {
		t.Fatalf("expected Empty Trash AlertDialog, texts=%v", tt.Texts())
	}

	// Esc inside AlertDialog closes ONLY the dialog and does NOT exit Settings!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Esc inside Empty Trash AlertDialog to stay in Settings")
	}
	if tt.HasText("确认清空回收站？") {
		t.Fatal("expected Esc to dismiss Empty Trash AlertDialog")
	}
	if fx.st.TrashCount() != 1 {
		t.Fatalf("expected TrashCount still 1 after canceling dialog, got %d", fx.st.TrashCount())
	}

	// Confirm Empty Trash
	if err := tt.Click("清空回收站"); err != nil {
		t.Fatalf("re-click 清空回收站 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认清空"); err != nil {
		t.Fatalf("click 确认清空 failed: %v", err)
	}
	tt.Frame()
	if fx.st.TrashCount() != 0 {
		t.Fatalf("expected TrashCount=0 after confirming empty trash, got %d", fx.st.TrashCount())
	}
	if !tt.HasText("回收站为空") {
		t.Fatalf("expected calm empty state '回收站为空', texts=%v", tt.Texts())
	}

	// Switch to About tab and trigger ReplayOnboarding
	if err := tt.Click("关于"); err != nil {
		t.Fatalf("click 关于 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("重新查看首次引导"); err != nil {
		t.Fatalf("click 重新查看首次引导 failed: %v", err)
	}
	tt.Frame()
	if !fx.app.shouldShowOnboarding() || !fx.app.onboardingReplay || tt.HasText("重新查看首次引导") {
		t.Fatalf("expected ReplayOnboarding to leave Settings and display onboarding view, replay=%v texts=%v", fx.app.onboardingReplay, tt.Texts())
	}
}

func TestSettingsNoForbiddenImports(t *testing.T) {
	data, err := os.ReadFile("settings_view.go")
	if err != nil {
		t.Fatalf("read settings_view.go: %v", err)
	}
	src := string(data)
	for _, forbidden := range []string{"lobe-mygo", "internal/nativeui", "ui.Hex(", "ui.RGBA("} {
		if strings.Contains(src, forbidden) {
			t.Fatalf("settings_view.go must not use %q", forbidden)
		}
	}
}

func TestSettingsHotkeyHelpers(t *testing.T) {
	if acc, ok := keyEventToAccelerator(ui.Alt, ui.KeySpace); !ok || acc != "Alt+Space" {
		t.Fatalf("expected Alt+Space, got %q ok=%v", acc, ok)
	}
	if acc, ok := keyEventToAccelerator(ui.Ctrl|ui.Shift|ui.Super, ui.KeyJ); !ok || acc != "Ctrl+Shift+Cmd+J" {
		t.Fatalf("expected Ctrl+Shift+Cmd+J, got %q ok=%v", acc, ok)
	}
	if _, ok := keyEventToAccelerator(0, ui.KeyA); ok {
		t.Fatal("expected bare letter without modifier to be rejected")
	}
	if acc, ok := keyEventToAccelerator(0, ui.KeyF9); !ok || acc != "F9" {
		t.Fatalf("expected bare function key F9 to succeed, got %q ok=%v", acc, ok)
	}
	caps := acceleratorToKeyCaps("Ctrl+Alt+Shift+Cmd+Space")
	if len(caps) != 1 || len(caps[0]) != 5 || caps[0][4] != "Space" {
		t.Fatalf("unexpected keycaps: %+v", caps)
	}
	// Ensure non-nil context still safe when testing update helper
	_ = context.Background()
}
