package shell

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type emptyOnboardingFixture struct {
	app      *App
	st       *state.AppState
	ops      *noteops.Service
	blobSvc  *blob.Service
	settings *config.DesktopSettingsStore
	dir      string
	cleanup  func()
}

func newEmptyOnboardingFixture(t *testing.T) *emptyOnboardingFixture {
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
		t.Fatalf("state.Refresh: %v", err)
	}

	app := NewApp(st)
	return &emptyOnboardingFixture{
		app:      app,
		st:       st,
		ops:      ops,
		blobSvc:  blobSvc,
		settings: settings,
		dir:      dir,
		cleanup: func() {
			app.Close()
			st.Close()
			_ = dbStore.Close()
		},
	}
}

func newOnboardingTester(app *App, dark bool) *ui.Tester {
	if dark {
		app.SetThemeMode(contracts.ThemeDark)
	} else {
		app.SetThemeMode(contracts.ThemeLight)
	}
	tt := ui.NewTesterWith(app.MainView, 1440, 900, ui.TesterOptions{
		Dark:        dark,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()
	tt.Frame()
	return tt
}

func clickOnboardingButton(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("Click(%q) failed: %v (texts=%v)", label, err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
}

func hashFileSHA256(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func saveOnboardingShot(t *testing.T, name string, tt *ui.Tester) {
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
	if dir := os.Getenv("ONBOARDING_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("[%s] write PNG: %v", name, err)
		}
	}
}

func TestOnboardingBackdropGenerationAndDeterminism(t *testing.T) {
	img1 := generateOnboardingBackdropImage(onboardingBackdropW, onboardingBackdropH)
	img2 := generateOnboardingBackdropImage(onboardingBackdropW, onboardingBackdropH)
	if img1.Bounds().Dx() != onboardingBackdropW || img1.Bounds().Dy() != onboardingBackdropH {
		t.Fatalf("unexpected backdrop bounds: %v", img1.Bounds())
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("expected deterministic offline Bayer 4x4 pixel-art backdrop")
	}

	// Verify sunlit blue sky, verdant meadow, and dark framing foliage canopy regions.
	skyPx := img1.RGBAAt(160, 20)
	meadowPx := img1.RGBAAt(160, 165)
	canopyPx := img1.RGBAAt(8, 8)
	if skyPx.B <= skyPx.R {
		t.Errorf("expected sunlit blue sky at (160,20), got %+v", skyPx)
	}
	if meadowPx.G <= meadowPx.R || meadowPx.G <= meadowPx.B {
		t.Errorf("expected green meadow at (160,165), got %+v", meadowPx)
	}
	if canopyPx.G <= canopyPx.R || canopyPx.G > 130 {
		t.Errorf("expected deep leafy canopy silhouette at (8,8), got %+v", canopyPx)
	}

	b1 := onboardingBackdropBitmap()
	b2 := onboardingBackdropBitmap()
	if b1 == nil || b1 != b2 {
		t.Fatal("expected onboardingBackdropBitmap() to return a cached singleton *ui.Bitmap")
	}
}

func TestOnboardingAutoTriggerAndNonEmptyGuard(t *testing.T) {
	// 1. Fresh empty workspace auto-triggers Step 1.
	empty := newEmptyOnboardingFixture(t)
	defer empty.cleanup()

	if !empty.app.shouldShowOnboarding() {
		t.Fatal("expected fresh empty workspace to show onboarding")
	}
	tt := newOnboardingTester(empty.app, false)
	if empty.app.OnboardingStep() != 1 {
		t.Fatalf("expected Step 1, got %d", empty.app.OnboardingStep())
	}

	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	for _, want := range []string{
		"Mote",
		"一个又快又安静的本地笔记应用。",
		"界面语言",
		"简体中文",
		"数据目录",
		"更改...",
		"随手记",
		defaultHK,
		"跳过",
		"下一步 ↵",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 1 missing expected text %q; texts=%v", want, tt.Texts())
		}
	}

	// 2. Non-empty workspace does NOT auto-trigger onboarding even when OnboardingCompleted is false.
	populated := newShellFixture(t)
	defer populated.cleanup()
	_ = populated.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = false
	})
	if populated.app.shouldShowOnboarding() {
		t.Fatal("expected non-empty workspace NOT to auto-trigger onboarding")
	}

	// 3. Empty workspace with OnboardingCompleted == true does NOT auto-trigger onboarding.
	emptyDone := newEmptyOnboardingFixture(t)
	defer emptyDone.cleanup()
	if err := emptyDone.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	}); err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}
	if emptyDone.app.shouldShowOnboarding() {
		t.Fatal("expected OnboardingCompleted=true workspace NOT to auto-trigger onboarding")
	}
}

func TestOnboardingStep1PreferencesAndNavigation(t *testing.T) {
	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()

	tt := newOnboardingTester(fx.app, false)

	// 1. Language SelectField opens design.Popover.Menu and persists UIPrefs.Language.
	clickOnboardingButton(t, tt, "简体中文")
	if !tt.HasText("English") {
		t.Fatalf("expected language popover menu showing 'English'; texts=%v", tt.Texts())
	}
	clickOnboardingButton(t, tt, "English")
	if got := fx.st.Prefs().Language; got != "en-US" {
		t.Fatalf("UIPrefs.Language = %q, want en-US", got)
	}
	if disk := state.LoadUIPrefs(fx.dir); disk.Language != "en-US" {
		t.Fatalf("persisted Language = %q, want en-US", disk.Language)
	}

	// Open again and press Esc to dismiss cleanly without exiting onboarding.
	clickOnboardingButton(t, tt, "English")
	if !tt.HasText("简体中文") {
		t.Fatalf("expected language popover menu showing '简体中文'; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 1 {
		t.Fatal("pressing Esc with language popover open must close only popover and stay on Step 1")
	}

	// Switch back to 简体中文.
	clickOnboardingButton(t, tt, "English")
	clickOnboardingButton(t, tt, "简体中文")
	if got := fx.st.Prefs().Language; got != "zh-CN" {
		t.Fatalf("UIPrefs.Language = %q, want zh-CN", got)
	}

	// 2. Data directory picker updates path pill and fires ToastSuccess.
	customDir := filepath.Join(t.TempDir(), "custom-mote-vault")
	fx.app.SetOnboardingDataDirPicker(func() (string, error) {
		return customDir, nil
	})
	clickOnboardingButton(t, tt, "更改...")
	if !tt.HasText("custom-mote-vault") {
		t.Fatalf("expected updated data directory pill 'custom-mote-vault'; texts=%v", tt.Texts())
	}
	if !tt.HasText("已设置数据目录") {
		t.Errorf("expected ToastSuccess '已设置数据目录'; texts=%v", tt.Texts())
	}

	// 3. Hotkey pill records & persists DesktopSettings.QuickNoteHotkey; Enter while recording does NOT advance.
	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	clickOnboardingButton(t, tt, defaultHK)
	if !tt.HasText("按下热键...") {
		t.Fatalf("expected hotkey recording state '按下热键...'; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 1 {
		t.Fatal("pressing Enter while recording hotkey must NOT advance to Step 2")
	}
	tt.Key(ui.Alt|ui.Shift, ui.KeyQ)
	tt.Frame()
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("DesktopSettings.QuickNoteHotkey = %q, want Alt+Shift+Q", got)
	}
	if !tt.HasText("随手记热键已更新") {
		t.Errorf("expected ToastSuccess '随手记热键已更新'; texts=%v", tt.Texts())
	}

	// 4. Click "下一步 ↵" -> Step 2; click "‹ 上一步" -> Step 1.
	clickOnboardingButton(t, tt, "下一步 ↵")
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Step 2 after clicking 下一步 ↵, got %d", fx.app.OnboardingStep())
	}
	for _, want := range []string{
		"带上已有的笔记",
		"导入的是副本，原来的文件不会被改动。也可以跳过，以后从菜单导入。",
		"导入文件夹",
		"Obsidian、Typora 或任何放着 Markdown 的文件夹",
		"选择...",
		"‹ 上一步",
		"开始使用 ↵",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 2 missing expected text %q; texts=%v", want, tt.Texts())
		}
	}

	clickOnboardingButton(t, tt, "‹ 上一步")
	if fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected Step 1 after clicking ‹ 上一步, got %d", fx.app.OnboardingStep())
	}

	// 5. Pressing Enter on Step 1 advances to Step 2.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Enter on Step 1 to advance to Step 2, got %d", fx.app.OnboardingStep())
	}
}

func TestOnboardingStep2CopyOnlyImportAndFinish(t *testing.T) {
	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()

	// Create an Obsidian-style directory with nested Markdown + image + wiki-link.
	srcDir := t.TempDir()
	subDir := filepath.Join(srcDir, "Knowledge")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir src subdir: %v", err)
	}
	rootMD := filepath.Join(srcDir, "welcome.md")
	nestedMD := filepath.Join(subDir, "architecture.md")
	nestedImg := filepath.Join(subDir, "diagram.png")

	if err := os.WriteFile(rootMD, []byte("# 欢迎笔记\n\n关联文档：[[architecture]]\n"), 0o644); err != nil {
		t.Fatalf("write root md: %v", err)
	}
	if err := os.WriteFile(nestedMD, []byte("# 架构说明\n\n![架构图](diagram.png)\n"), 0o644); err != nil {
		t.Fatalf("write nested md: %v", err)
	}
	if err := os.WriteFile(nestedImg, makeSamplePNG(t, 28, 20, color.RGBA{R: 59, G: 120, B: 231, A: 255}), 0o644); err != nil {
		t.Fatalf("write nested png: %v", err)
	}

	beforeRoot := hashFileSHA256(t, rootMD)
	beforeNested := hashFileSHA256(t, nestedMD)
	beforeImg := hashFileSHA256(t, nestedImg)

	tt := newOnboardingTester(fx.app, true)
	clickOnboardingButton(t, tt, "下一步 ↵")

	fx.app.SetOnboardingImportPicker(func() (string, error) {
		return srcDir, nil
	})
	clickOnboardingButton(t, tt, "选择...")

	waitUntil(t, 4*time.Second, "copy-only folder import to finish", func() bool {
		st := fx.app.onboardingUI()
		onboardingStateMu.Lock()
		done := !st.importing && st.importResult != nil
		onboardingStateMu.Unlock()
		return done && len(fx.st.Snapshot().Notes) >= 2
	})
	tt.Frame()
	tt.Frame()

	// Must remain latched on Step 2 so user sees the live imported count badge before clicking 开始使用 ↵.
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected onboarding latched on Step 2 after import, show=%v step=%d",
			fx.app.shouldShowOnboarding(), fx.app.OnboardingStep())
	}
	if !tt.HasText("已导入 2 篇") {
		t.Errorf("expected live imported count badge '已导入 2 篇'; texts=%v", tt.Texts())
	}
	if !tt.HasText("已导入 2 篇笔记") {
		t.Errorf("expected detailed import summary '已导入 2 篇笔记'; texts=%v", tt.Texts())
	}
	if !tt.HasText("导入完成") {
		t.Errorf("expected ToastSuccess '导入完成'; texts=%v", tt.Texts())
	}

	// Verify source files are 100% untouched.
	if hashFileSHA256(t, rootMD) != beforeRoot ||
		hashFileSHA256(t, nestedMD) != beforeNested ||
		hashFileSHA256(t, nestedImg) != beforeImg {
		t.Fatal("original source files were mutated during copy-only import")
	}

	// Verify .zip import also works cleanly on Step 2.
	zipPath := filepath.Join(t.TempDir(), "notes.zip")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	fw, err := zw.Create("from-zip.md")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	_, _ = fw.Write([]byte("# 来自 Zip\n\n离线副本导入。\n"))
	_ = zw.Close()
	if err := os.WriteFile(zipPath, zbuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	beforeZip := hashFileSHA256(t, zipPath)

	fx.app.SetOnboardingImportPicker(func() (string, error) {
		return zipPath, nil
	})
	clickOnboardingButton(t, tt, "选择...")
	waitUntil(t, 4*time.Second, "zip archive import to finish", func() bool {
		return len(fx.st.Snapshot().Notes) >= 3
	})
	tt.Frame()
	if hashFileSHA256(t, zipPath) != beforeZip {
		t.Fatal("source .zip file was mutated during import")
	}

	// Finish onboarding -> persists OnboardingCompleted=true and transitions smoothly into Home.
	clickOnboardingButton(t, tt, "开始使用 ↵")
	if fx.app.shouldShowOnboarding() {
		t.Fatal("expected onboarding to close after clicking 开始使用 ↵")
	}
	if !fx.st.Prefs().OnboardingCompleted {
		t.Fatal("expected UIPrefs.OnboardingCompleted=true in memory")
	}
	if disk := state.LoadUIPrefs(fx.dir); !disk.OnboardingCompleted {
		t.Fatal("expected UIPrefs.OnboardingCompleted=true persisted to ui_prefs.json")
	}
	if fx.app.CurrentRoute() != RouteHome || fx.app.CurrentTarget().Kind != state.NavHome {
		t.Fatalf("expected smooth transition to RouteHome/NavHome, got route=%v target=%+v",
			fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
}

func TestOnboardingSkipAndReplayOnNonEmptyWorkspace(t *testing.T) {
	// 1. Clicking "跳过" immediately dismisses onboarding and persists OnboardingCompleted=true.
	empty := newEmptyOnboardingFixture(t)
	defer empty.cleanup()

	ttEmpty := newOnboardingTester(empty.app, true)
	clickOnboardingButton(t, ttEmpty, "跳过")
	if empty.app.shouldShowOnboarding() {
		t.Fatal("expected 跳过 to close onboarding")
	}
	if !empty.st.Prefs().OnboardingCompleted {
		t.Fatal("expected 跳过 to persist OnboardingCompleted=true")
	}
	if disk := state.LoadUIPrefs(empty.dir); !disk.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted=true written to ui_prefs.json on skip")
	}

	// 2. Non-empty workspace -> ReplayOnboarding() opens Step 1 and completes cleanly on Enter -> Enter.
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newOnboardingTester(fx.app, false)
	if fx.app.shouldShowOnboarding() {
		t.Fatal("non-empty workspace must not start in onboarding")
	}

	fx.app.OpenSettingsSection("about")
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Settings open before replay")
	}

	fx.app.ReplayOnboarding()
	tt.Frame()
	tt.Frame()
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected ReplayOnboarding on non-empty workspace to show Step 1, show=%v step=%d",
			fx.app.shouldShowOnboarding(), fx.app.OnboardingStep())
	}
	if !tt.HasText("一个又快又安静的本地笔记应用。") {
		t.Fatalf("expected Step 1 hero on replay; texts=%v", tt.Texts())
	}

	// Enter -> Step 2 -> Enter -> Complete & land in Home.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Enter to move replayed onboarding to Step 2, got %d", fx.app.OnboardingStep())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.shouldShowOnboarding() {
		t.Fatal("expected Enter on Step 2 to finish replayed onboarding")
	}
	if fx.app.CurrentRoute() != RouteHome {
		t.Fatalf("expected RouteHome after completing replay, got %v", fx.app.CurrentRoute())
	}

	// Replay a second time resets cleanly to Step 1.
	fx.app.ReplayOnboarding()
	tt.Frame()
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected second ReplayOnboarding to reset cleanly to Step 1, show=%v step=%d",
			fx.app.shouldShowOnboarding(), fx.app.OnboardingStep())
	}
}

func TestOnboardingHeadless1440x900Renders(t *testing.T) {
	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()

	// Use clean "~/.mote" path display for authentic visual verification.
	fx.app.onboardingUI().dataDirOverride = "~/.mote"

	// 1. Step 1 under Light host theme (frosted cards MUST stay cohesive dark glass).
	ttLight := newOnboardingTester(fx.app, false)
	saveOnboardingShot(t, "quiet-onboarding-step1-light-host", ttLight)

	img1 := ttLight.Image()
	if img1.Bounds().Dx() != 1440 || img1.Bounds().Dy() != 900 {
		t.Fatalf("expected 1440x900 render, got %v", img1.Bounds())
	}
	skySample := img1.RGBAAt(720, 64)
	cardSample := img1.RGBAAt(720, 500)
	if skySample.B < 90 || skySample.B <= skySample.R {
		t.Errorf("expected sunlit blue sky at (720,64), got %+v", skySample)
	}
	if cardSample.R > 95 || cardSample.G > 95 || cardSample.B > 105 {
		t.Errorf("expected dark frosted glass card at (720,500), got %+v", cardSample)
	}

	// 2. Step 1 with language popover menu open.
	clickOnboardingButton(t, ttLight, "简体中文")
	saveOnboardingShot(t, "quiet-onboarding-step1-lang-menu", ttLight)
	ttLight.Key(0, ui.KeyEscape)
	ttLight.Frame()

	// 3. Step 2 idle render.
	clickOnboardingButton(t, ttLight, "下一步 ↵")
	saveOnboardingShot(t, "quiet-onboarding-step2-idle", ttLight)

	// 4. Step 2 post-import render with live count badge + summary + Toast.
	srcDir := t.TempDir()
	vaultDir := filepath.Join(srcDir, "MyVault")
	subDir := filepath.Join(vaultDir, "Notes")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "hello.md"), []byte("# 欢迎来到 Mote\n\n![封面](cover.png)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subDir, "cover.png"), makeSamplePNG(t, 20, 20, color.RGBA{R: 52, G: 199, B: 89, A: 255}), 0o644)

	fx.app.SetOnboardingImportPicker(func() (string, error) { return vaultDir, nil })
	clickOnboardingButton(t, ttLight, "选择...")
	waitUntil(t, 4*time.Second, "snapshot import complete", func() bool {
		st := fx.app.onboardingUI()
		onboardingStateMu.Lock()
		ready := !st.importing && st.importResult != nil
		onboardingStateMu.Unlock()
		return ready
	})
	ttLight.Frame()
	if !ttLight.HasText("导入完成") {
		t.Errorf("expected Toaster '导入完成' visible above onboarding; texts=%v", ttLight.Texts())
	}
	saveOnboardingShot(t, "quiet-onboarding-step2-imported", ttLight)
}
