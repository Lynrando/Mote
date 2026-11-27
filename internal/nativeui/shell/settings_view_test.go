package shell

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func saveSettingsShot(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatalf("[%s] tester.Image() returned nil", name)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("[%s] png.Encode failed: %v", name, err)
	}
	if buf.Len() == 0 {
		t.Fatalf("[%s] encoded PNG is empty", name)
	}
	if dir := os.Getenv("SETTINGS_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("[%s] write PNG: %v", name, err)
		}
	}
}

func newSettingsTester(fx *shellFixture, dark bool) *ui.Tester {
	if dark {
		fx.app.SetThemeMode(theme.ThemeDark)
	} else {
		fx.app.SetThemeMode(theme.ThemeLight)
	}
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        dark,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()
	return tt
}

func clickAccessNode(t *testing.T, tt *ui.Tester, role ui.Role, name string) {
	t.Helper()
	node, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("access node role=%v name=%q not found; texts=%q", role, name, tt.Texts())
	}
	tt.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	tt.Frame()
}

func TestFullPageSettingsNavigationAndExit(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.richNoteID})
	tt := newSettingsTester(fx, true)

	// 1. Click sidebar bottom "设置" enters full-page Settings in-place.
	clickAccessNode(t, tt, ui.RoleButton, "设置")
	if !fx.app.SettingsOpen() {
		t.Fatal("expected clicking sidebar '设置' to open full-page Settings")
	}
	if tt.HasText("搜索文档...") {
		t.Fatal("regular workspace search bar must be hidden while full-page Settings is active")
	}
	if !tt.HasText("通用") || !tt.HasText("自动下载网络图片") {
		t.Fatalf("expected General settings content on entry, texts=%q", tt.Texts())
	}

	// 2. Verify all 6 left navigation items switch sections smoothly.
	sections := []struct {
		navLabel  string
		wantSec   string
		wantTexts []string
	}{
		{navLabel: "外观", wantSec: "appearance", wantTexts: []string{"应用主题", "文档排版预设", "纸张宽度"}},
		{navLabel: "快捷键", wantSec: "shortcuts", wantTexts: []string{"全局快捷键", "随手记（Quick Note）全局热键", "应用内快捷键速查"}},
		{navLabel: "文档库", wantSec: "library", wantTexts: []string{"本地存储与迁移", "模板与可选单数据库", fx.st.DataDir()}},
		{navLabel: "回收站", wantSec: "trash", wantTexts: []string{"待回收笔记", "废弃白板", "废弃目录", "清空回收站"}},
		{navLabel: "关于", wantSec: "about", wantTexts: []string{"纯原生 Go GPU", "16 工具", "重新查看首次引导"}},
		{navLabel: "通用", wantSec: "general", wantTexts: []string{"界面语言", "启动时打开", "快捷新建默认类型", "退格键回到标题"}},
	}
	for _, tc := range sections {
		clickAccessNode(t, tt, ui.RoleButton, tc.navLabel)
		if got := fx.app.CurrentSettingsSection(); got != tc.wantSec {
			t.Fatalf("section after clicking %q = %q, want %q", tc.navLabel, got, tc.wantSec)
		}
		for _, txt := range tc.wantTexts {
			if !tt.HasText(txt) {
				t.Errorf("section %q missing expected text %q", tc.wantSec, txt)
			}
		}
	}

	// 3. Click bottom-left "返回" closes Settings and restores previous active note target.
	clickAccessNode(t, tt, ui.RoleButton, "返回")
	if fx.app.SettingsOpen() {
		t.Fatal("expected clicking '返回' to close Settings")
	}
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavNote || cur.ID != fx.richNoteID {
		t.Fatalf("expected workspace target preserved (%s), got %+v", fx.richNoteID, cur)
	}

	// 4. Re-open Settings and press Esc to exit cleanly.
	fx.app.OpenSettings()
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Settings reopened")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.SettingsOpen() {
		t.Fatal("expected Esc to close full-page Settings when not recording a hotkey")
	}
}

func TestFullPageSettingsGeneralAndAppearancePersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newSettingsTester(fx, false)
	fx.app.OpenSettingsSection("general")
	tt.Frame()

	// 1. Toggle StartupOpen: default "home" -> click "上次文档" -> "last"
	if err := tt.Click("上次文档"); err != nil {
		t.Fatalf("click '上次文档': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().StartupOpen; got != state.StartupOpenLast {
		t.Fatalf("StartupOpen = %q, want %q", got, state.StartupOpenLast)
	}

	// 2. Select Language: "简体中文" -> "English"
	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("click '简体中文' select trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("English"); err != nil {
		t.Fatalf("choose 'English': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().Language; got != "en-US" {
		t.Fatalf("Language = %q, want en-US", got)
	}

	// 3. Select QuickCreateDefault: "记住上次" -> "无限白板"
	if err := tt.Click("记住上次"); err != nil {
		t.Fatalf("click '记住上次' select trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("无限白板"); err != nil {
		t.Fatalf("choose '无限白板': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().QuickCreateDefault; got != state.QuickCreateWhiteboard {
		t.Fatalf("QuickCreateDefault = %q, want %q", got, state.QuickCreateWhiteboard)
	}

	// 4. Toggle all 3 switches (AutoLocalizeImages, HideOnClose, BackspaceToTitle)
	clickAccessNode(t, tt, ui.RoleSwitch, "自动下载网络图片")
	if fx.settings.Get().AutoLocalizeImages {
		t.Fatal("expected AutoLocalizeImages=false after toggle")
	}
	if fx.st.Snapshot().DesktopSettings.AutoLocalizeImages {
		t.Fatal("expected snapshot AutoLocalizeImages=false after toggle")
	}

	clickAccessNode(t, tt, ui.RoleSwitch, "关闭窗口时隐藏到托盘")
	if fx.settings.Get().HideOnClose {
		t.Fatal("expected HideOnClose=false after toggle")
	}

	clickAccessNode(t, tt, ui.RoleSwitch, "退格键回到标题")
	if fx.st.Prefs().BackspaceToTitle {
		t.Fatal("expected BackspaceToTitle=false after toggle")
	}

	// Verify UIPrefs actually persisted to disk (<data_dir>/ui_prefs.json).
	diskPrefs := state.LoadUIPrefs(fx.st.DataDir())
	if diskPrefs.Language != "en-US" ||
		diskPrefs.StartupOpen != state.StartupOpenLast ||
		diskPrefs.QuickCreateDefault != state.QuickCreateWhiteboard ||
		diskPrefs.BackspaceToTitle {
		t.Fatalf("persisted UIPrefs mismatch: %+v", diskPrefs)
	}

	// 5. Switch to Appearance tab and verify ThemeMode, Typography, PaperWidth.
	clickAccessNode(t, tt, ui.RoleButton, "外观")
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click '深色': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().ThemeMode; got != theme.ThemeDark {
		t.Fatalf("ThemeMode = %q, want %q", got, theme.ThemeDark)
	}

	if err := tt.Click("Craft 精致"); err != nil {
		t.Fatalf("click 'Craft 精致': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().Typography; got != theme.TypographyCraft {
		t.Fatalf("Typography = %q, want %q", got, theme.TypographyCraft)
	}

	if err := tt.Click("宽幅 1120px"); err != nil {
		t.Fatalf("click '宽幅 1120px': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().PaperWidth; got != theme.WidthWide {
		t.Fatalf("PaperWidth = %d, want %d", got, theme.WidthWide)
	}
}

func TestFullPageSettingsShortcutsRecordingAndReset(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newSettingsTester(fx, true)
	fx.app.OpenSettingsSection("shortcuts")
	tt.Frame()

	// 1. Focus HotkeyInput and verify Esc does NOT close Settings while recording.
	clickAccessNode(t, tt, ui.RoleTextField, "随手记全局热键")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("pressing Esc while HotkeyInput is focused must NOT close Settings")
	}

	// 2. Record a valid new global hotkey (Ctrl+Shift+P -> CmdOrCtrl+Shift+P or Ctrl+Shift+P).
	tt.Key(ui.Alt|ui.Shift, ui.KeyQ)
	tt.Frame()
	gotAcc := fx.settings.Get().QuickNoteHotkey
	if gotAcc != "Alt+Shift+Q" {
		t.Fatalf("QuickNoteHotkey = %q after Alt+Shift+Q, want Alt+Shift+Q", gotAcc)
	}
	if !tt.HasText("随手记热键已更新") {
		t.Errorf("expected Quiet toast '随手记热键已更新' after hotkey update")
	}

	// 3. Attempting to record a conflicting in-app shortcut (Cmd+K) is refused.
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if fx.settings.Get().QuickNoteHotkey != "Alt+Shift+Q" {
		t.Fatalf("conflicting hotkey should be refused, got %q", fx.settings.Get().QuickNoteHotkey)
	}

	// 4. Click "重置默认" restores config.DefaultQuickNoteHotkey ("Alt+Space").
	clickAccessNode(t, tt, ui.RoleButton, "重置默认")
	if got := fx.settings.Get().QuickNoteHotkey; got != config.DefaultQuickNoteHotkey {
		t.Fatalf("QuickNoteHotkey after reset = %q, want %q", got, config.DefaultQuickNoteHotkey)
	}
}

func TestFullPageSettingsLibraryImportExportTemplatesDatabase(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newSettingsTester(fx, false)
	fx.app.OpenSettingsSection("library")
	tt.Frame()

	// 1. Import Markdown file via Settings -> 文档库 -> 导入文件
	beforeNotes := len(fx.st.Snapshot().Notes)
	fx.app.SetOpenImportFilesFunc(func() ([]field.File, error) {
		return []field.File{
			{Name: "from-settings.md", Data: []byte("# 来自设置页导入\n\n测试 Markdown 文件导入。")},
		}, nil
	})
	clickAccessNode(t, tt, ui.RoleButton, "导入文件 (.md / .zip)")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(fx.st.Snapshot().Notes) > beforeNotes {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(fx.st.Snapshot().Notes) <= beforeNotes {
		t.Fatal("expected file import from Settings -> 文档库 to create note")
	}
	fx.app.SetOpenImportFilesFunc(nil)

	// 2. Import Obsidian folder (nested .md + local .png image) via Settings -> 文档库 -> 导入文件夹
	vaultDir := t.TempDir()
	subDir := filepath.Join(vaultDir, "ObsidianSub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir vault subdir: %v", err)
	}
	imgBytes := makeSamplePNG(t, 24, 24, color.RGBA{R: 59, G: 120, B: 231, A: 255})
	if err := os.WriteFile(filepath.Join(subDir, "diagram.png"), imgBytes, 0o644); err != nil {
		t.Fatalf("write vault image: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "vault-note.md"), []byte("# Vault 笔记\n\n![示意图](diagram.png)\n"), 0o644); err != nil {
		t.Fatalf("write vault md: %v", err)
	}

	beforeDirNotes := len(fx.st.Snapshot().Notes)
	fx.app.SetOpenImportDirFunc(func() (string, error) { return vaultDir, nil })
	clickAccessNode(t, tt, ui.RoleButton, "导入文件夹")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(fx.st.Snapshot().Notes) > beforeDirNotes {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(fx.st.Snapshot().Notes) <= beforeDirNotes {
		t.Fatal("expected folder import from Settings -> 文档库 to create note")
	}
	tt.Frame()
	if !tt.HasText("导入完成") {
		t.Errorf("expected stats toast '导入完成' after folder import")
	}
	fx.app.SetOpenImportDirFunc(nil)

	// 3. Export full workspace .zip
	var (
		expMu   sync.Mutex
		expName string
		expLen  int
	)
	fx.app.SetSaveFileFunc(func(defaultName string, data []byte, _ string, _ []string) (string, error) {
		expMu.Lock()
		expName = defaultName
		expLen = len(data)
		expMu.Unlock()
		return "/tmp/" + defaultName, nil
	})
	clickAccessNode(t, tt, ui.RoleButton, "导出全库备份 (.zip)")
	expMu.Lock()
	if !strings.HasSuffix(expName, ".zip") || expLen < 64 {
		expMu.Unlock()
		t.Fatalf("expected non-empty .zip backup, got name=%q len=%d", expName, expLen)
	}
	expMu.Unlock()

	// 4. Toggle optional single Database OFF -> ON, then open Database view.
	clickAccessNode(t, tt, ui.RoleSwitch, "启用单数据库")
	if fx.st.Snapshot().Database != nil {
		t.Fatal("expected Database disabled after toggling switch OFF")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "打开数据库视图"); ok {
		t.Fatal("expected '打开数据库视图' hidden when Database is disabled")
	}
	clickAccessNode(t, tt, ui.RoleSwitch, "启用单数据库")
	if fx.st.Snapshot().Database == nil {
		t.Fatal("expected Database re-enabled after toggling switch ON")
	}
	clickAccessNode(t, tt, ui.RoleButton, "打开数据库视图")
	if fx.app.SettingsOpen() {
		t.Fatal("expected Settings closed after clicking '打开数据库视图'")
	}
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavDatabase {
		t.Fatalf("expected NavDatabase, got %+v", cur)
	}

	// 5. Open Templates view from Settings -> 文档库.
	fx.app.OpenSettingsSection("library")
	tt.Frame()
	clickAccessNode(t, tt, ui.RoleButton, "管理模板")
	if fx.app.SettingsOpen() {
		t.Fatal("expected Settings closed after clicking '管理模板'")
	}
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavTemplates {
		t.Fatalf("expected NavTemplates, got %+v", cur)
	}
}

func TestFullPageSettingsTrashFilterRestoreDeleteEmptyAndToasts(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newSettingsTester(fx, true)
	fx.app.OpenSettingsSection("trash")
	tt.Frame()

	// 1. All 3 soft-deleted items appear initially (1 note + 1 whiteboard + 1 folder).
	for _, want := range []string{"待回收笔记", "废弃白板", "废弃目录"} {
		if !tt.HasText(want) {
			t.Fatalf("expected trash item %q visible under '全部'", want)
		}
	}

	// 2. Filter "文档 (2)" hides folder, shows note & whiteboard.
	if err := tt.Click("文档 (2)"); err != nil {
		t.Fatalf("click '文档 (2)': %v", err)
	}
	tt.Frame()
	if tt.HasText("废弃目录") {
		t.Fatal("folder should be hidden under '文档' filter")
	}
	if !tt.HasText("待回收笔记") || !tt.HasText("废弃白板") {
		t.Fatal("note and whiteboard should be visible under '文档' filter")
	}

	// 3. Filter "文件夹 (1)" shows folder only.
	if err := tt.Click("文件夹 (1)"); err != nil {
		t.Fatalf("click '文件夹 (1)': %v", err)
	}
	tt.Frame()
	if !tt.HasText("废弃目录") || tt.HasText("待回收笔记") {
		t.Fatal("only folder should be visible under '文件夹' filter")
	}

	// Return to "全部 (3)".
	if err := tt.Click("全部 (3)"); err != nil {
		t.Fatalf("click '全部 (3)': %v", err)
	}
	tt.Frame()

	// 4. Restore first item -> verify item restored + Quiet capsule toast "已还原".
	fx.app.QuietToasts().Clear()
	beforeActiveNotes := len(fx.st.Snapshot().Notes)
	beforeActiveWBs := len(fx.st.Snapshot().Whiteboards)
	clickAccessNode(t, tt, ui.RoleButton, "还原")
	if len(fx.st.Snapshot().Notes) == beforeActiveNotes && len(fx.st.Snapshot().Whiteboards) == beforeActiveWBs {
		t.Fatal("expected clicking '还原' to restore a deleted document")
	}
	if !tt.HasText("已还原") {
		t.Fatalf("expected Quiet capsule toast '已还原', toasts=%+v", fx.app.QuietToasts().Snapshot())
	}

	// 5. Permanently delete next item -> verify Quiet capsule toast "删除成功".
	fx.app.QuietToasts().Clear()
	beforeDeletedTotal := len(fx.st.Snapshot().DeletedNotes) + len(fx.st.Snapshot().DeletedWhiteboards) + len(fx.st.Snapshot().DeletedFolders)
	clickAccessNode(t, tt, ui.RoleButton, "永久删除")
	afterDeletedTotal := len(fx.st.Snapshot().DeletedNotes) + len(fx.st.Snapshot().DeletedWhiteboards) + len(fx.st.Snapshot().DeletedFolders)
	if afterDeletedTotal != beforeDeletedTotal-1 {
		t.Fatalf("expected trash count %d -> %d, got %d", beforeDeletedTotal, beforeDeletedTotal-1, afterDeletedTotal)
	}
	if !tt.HasText("删除成功") {
		t.Fatalf("expected Quiet capsule toast '删除成功', toasts=%+v", fx.app.QuietToasts().Snapshot())
	}

	// 6. Empty trash confirmation + Esc cancel + Confirm clear.
	clickAccessNode(t, tt, ui.RoleButton, "清空回收站")
	if !tt.HasText("确认清空") {
		t.Fatal("expected inline empty-trash confirmation banner")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.SettingsOpen() || tt.HasText("确认清空") {
		t.Fatal("expected Esc to cancel empty-trash confirmation without closing Settings")
	}

	fx.app.QuietToasts().Clear()
	clickAccessNode(t, tt, ui.RoleButton, "清空回收站")
	clickAccessNode(t, tt, ui.RoleButton, "确认清空")
	if len(fx.st.Snapshot().DeletedNotes)+len(fx.st.Snapshot().DeletedWhiteboards)+len(fx.st.Snapshot().DeletedFolders) != 0 {
		t.Fatal("expected trash to be completely empty after confirming clear")
	}
	if !tt.HasText("回收站为空") {
		t.Fatal("expected empty state '回收站为空'")
	}
	if !tt.HasText("删除成功") {
		t.Fatal("expected Quiet capsule toast '删除成功' after emptying trash")
	}
}

func TestFullPageSettingsAboutAndReplayOnboardingHook(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newSettingsTester(fx, true)
	fx.app.OpenSettingsSection("about")
	tt.Frame()

	for _, want := range []string{"Mote", "纯原生 Go GPU", "16 工具", "重新查看首次引导"} {
		if !tt.HasText(want) {
			t.Errorf("About section missing text %q", want)
		}
	}

	callbackFired := false
	fx.app.SetReplayOnboarding(func() {
		callbackFired = true
	})

	clickAccessNode(t, tt, ui.RoleButton, "重新查看首次引导 (Onboarding)")
	if !callbackFired {
		t.Fatal("expected SetReplayOnboarding callback to be invoked")
	}
	if !fx.app.replayOnboardingRequested() {
		t.Fatal("expected replayOnboardingRequested() == true for #8 onboarding_view.go hook")
	}
	if fx.app.SettingsOpen() {
		t.Fatal("expected Settings to close when replaying onboarding")
	}

	fx.app.clearReplayOnboarding()
	if fx.app.replayOnboardingRequested() {
		t.Fatal("expected clearReplayOnboarding() to reset replay flag")
	}
}

func TestFullPageSettingsVisualSnapshotsLightAndDark(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	// Add a second soft-deleted note so the Trash screenshot looks rich and realistic.
	ctx := context.Background()
	extraNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "旧版会议纪要草稿", Content: "待归档内容"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_, _ = fx.ops.DeleteNote(ctx, extraNote.ID, false)
	_ = fx.st.Refresh(ctx)

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "dark", dark: true},
		{name: "light", dark: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := newSettingsTester(fx, tc.dark)
			pal := theme.PaletteFor(tc.dark)

			for _, sec := range []string{"general", "appearance", "shortcuts", "library", "trash", "about"} {
				fx.app.OpenSettingsSection(sec)
				tt.Frame()
				saveSettingsShot(t, "settings-"+sec+"-"+tc.name, tt)

				// On general tab, verify authentic 2-tier Quiet.md surface pixel contrast
				// (BgSidebar on left x=20 vs BgPaper on right x=1250).
				if sec == "general" {
					img := tt.Image()
					sbPx := img.RGBAAt(20, 700)
					paperPx := img.RGBAAt(1250, 700)
					absDiff := func(a, b uint8) int {
						if a > b {
							return int(a - b)
						}
						return int(b - a)
					}
					sbErr := absDiff(sbPx.R, pal.BgSidebar.R) + absDiff(sbPx.G, pal.BgSidebar.G) + absDiff(sbPx.B, pal.BgSidebar.B)
					paperErr := absDiff(paperPx.R, pal.BgPaper.R) + absDiff(paperPx.G, pal.BgPaper.G) + absDiff(paperPx.B, pal.BgPaper.B)
					if sbErr > 12 {
						t.Errorf("[%s] settings sidebar pixel %+v != BgSidebar %+v", tc.name, sbPx, pal.BgSidebar)
					}
					if paperErr > 12 {
						t.Errorf("[%s] settings canvas pixel %+v != BgPaper %+v", tc.name, paperPx, pal.BgPaper)
					}
				}
			}

			// Capture Trash with top-center Quiet capsule Toast overlay visible.
			fx.app.OpenSettingsSection("trash")
			fx.app.QuietToasts().Clear()
			fx.app.pushQuietToast(QuietToastItem{Kind: QuietToastSuccess, Message: "删除成功"})
			tt.Frame()
			saveSettingsShot(t, "settings-trash-toast-"+tc.name, tt)
			fx.app.QuietToasts().Clear()
			fx.app.CloseSettings()
		})
	}
}
