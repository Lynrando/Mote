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
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type emptyShellFixture struct {
	app      *App
	st       *state.AppState
	ops      *noteops.Service
	blobSvc  *blob.Service
	settings *config.DesktopSettingsStore
	dir      string
	cleanup  func()
}

func newEmptyShellFixture(t *testing.T) *emptyShellFixture {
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
	return &emptyShellFixture{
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
		app.SetThemeMode(theme.ThemeDark)
	} else {
		app.SetThemeMode(theme.ThemeLight)
	}
	tt := ui.NewTesterWith(app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        dark,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()
	return tt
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

func hashFileBytes(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestOnboardingBackdropGenerationAndCaching(t *testing.T) {
	img1 := generateOnboardingBackdropImage(onboardingBackdropW, onboardingBackdropH)
	img2 := generateOnboardingBackdropImage(onboardingBackdropW, onboardingBackdropH)
	if img1.Bounds().Dx() != onboardingBackdropW || img1.Bounds().Dy() != onboardingBackdropH {
		t.Fatalf("unexpected backdrop bounds: %v", img1.Bounds())
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("expected deterministic offline pixel-art backdrop")
	}

	// Verify distinct sky, sunlit cloud/meadow, and deep framing foliage regions exist.
	skyPx := img1.RGBAAt(160, 20)     // upper center sky should be serene blue (B > R)
	meadowPx := img1.RGBAAt(160, 165) // lower center meadow should be verdant green (G > R and G > B)
	canopyPx := img1.RGBAAt(8, 8)     // top-left corner canopy should be deep green foliage (G > R, dark)
	if skyPx.B <= skyPx.R {
		t.Errorf("expected blue summer sky at (160,20), got %+v", skyPx)
	}
	if meadowPx.G <= meadowPx.R || meadowPx.G <= meadowPx.B {
		t.Errorf("expected green meadow at (160,165), got %+v", meadowPx)
	}
	if canopyPx.G <= canopyPx.R || canopyPx.G > 130 {
		t.Errorf("expected shaded canopy silhouette at (8,8), got %+v", canopyPx)
	}

	b1 := onboardingBackdropBitmap()
	b2 := onboardingBackdropBitmap()
	if b1 == nil || b1 != b2 {
		t.Fatal("expected onboardingBackdropBitmap() to return a cached singleton *ui.Bitmap")
	}
}

func TestOnboardingAutoTriggerAndNonEmptyGuard(t *testing.T) {
	// 1. Fresh empty workspace auto-shows Onboarding Step 1.
	empty := newEmptyShellFixture(t)
	defer empty.cleanup()

	if !empty.app.OnboardingOpen() {
		t.Fatal("expected fresh empty workspace to auto-open Onboarding")
	}
	tt := newOnboardingTester(empty.app, true)
	if !empty.app.OnboardingOpen() || empty.app.OnboardingStep() != 1 {
		t.Fatalf("expected Onboarding active at step 1, open=%v step=%d", empty.app.OnboardingOpen(), empty.app.OnboardingStep())
	}
	for _, want := range []string{
		"Mote",
		"一个又快又安静的本地笔记应用。",
		"界面语言",
		"数据目录",
		"随手记",
		"跳过",
		"下一步",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 1 missing expected text %q; texts=%q", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "设置"); ok {
		t.Fatal("background workspace controls must be inert while full-screen Onboarding modal is active")
	}

	// 2. Non-empty workspace does NOT auto-trigger Onboarding (even if OnboardingCompleted is false).
	populated := newShellFixture(t)
	defer populated.cleanup()

	if populated.app.OnboardingOpen() {
		t.Fatal("expected non-empty workspace NOT to auto-trigger Onboarding")
	}
	ttPop := newOnboardingTester(populated.app, true)
	if ttPop.HasText("一个又快又安静的本地笔记应用。") {
		t.Fatal("Onboarding overlay must not appear on a non-empty workspace")
	}

	// 3. Empty workspace with OnboardingCompleted == true does NOT auto-trigger.
	emptyDone := newEmptyShellFixture(t)
	defer emptyDone.cleanup()
	if err := emptyDone.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	}); err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}
	if emptyDone.app.OnboardingOpen() {
		t.Fatal("expected OnboardingCompleted=true workspace NOT to auto-open Onboarding")
	}
}

func TestOnboardingStep1ConfigAndNavigation(t *testing.T) {
	fx := newEmptyShellFixture(t)
	defer fx.cleanup()

	tt := newOnboardingTester(fx.app, true)

	// 1. Language selector persists UIPrefs.Language to memory & disk.
	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("click '简体中文': %v", err)
	}
	tt.Frame()
	if err := tt.Click("English"); err != nil {
		t.Fatalf("choose 'English': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().Language; got != "en-US" {
		t.Fatalf("UIPrefs.Language = %q, want en-US", got)
	}
	if disk := state.LoadUIPrefs(fx.dir); disk.Language != "en-US" {
		t.Fatalf("persisted Language = %q, want en-US", disk.Language)
	}

	// Switch back to 简体中文.
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click 'English': %v", err)
	}
	tt.Frame()
	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("choose '简体中文': %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().Language; got != "zh-CN" {
		t.Fatalf("UIPrefs.Language = %q, want zh-CN", got)
	}

	// 2. Data directory picker updates displayed path and fires Quiet capsule Toast.
	customDir := filepath.Join(t.TempDir(), "custom-mote-vault")
	fx.app.SetOnboardingDataDirPicker(func() (string, error) {
		return customDir, nil
	})
	clickAccessNode(t, tt, ui.RoleButton, "更改…")
	if !tt.HasText("custom-mote-vault") {
		t.Fatalf("expected updated data directory badge in Card 2; texts=%q", tt.Texts())
	}
	if !tt.HasText("已设置数据目录") {
		t.Errorf("expected Quiet capsule Toast '已设置数据目录'; texts=%q", tt.Texts())
	}

	// 3. Hotkey recorder records and persists DesktopSettings.QuickNoteHotkey,
	//    and Enter while recording must NOT jump to Step 2.
	clickAccessNode(t, tt, ui.RoleTextField, "随手记全局热键")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 1 {
		t.Fatal("pressing Enter while HotkeyInput is focused must NOT advance to Step 2")
	}
	tt.Key(ui.Alt|ui.Shift, ui.KeyQ)
	tt.Frame()
	if got := fx.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("DesktopSettings.QuickNoteHotkey = %q, want Alt+Shift+Q", got)
	}
	if !tt.HasText("随手记热键已更新") {
		t.Errorf("expected Quiet Toast '随手记热键已更新'")
	}

	// 4. Click "下一步 ↵" advances to Step 2; click "‹ 上一步" returns to Step 1.
	clickAccessNode(t, tt, ui.RoleButton, "下一步 ↵")
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected step 2 after clicking 下一步, got %d", fx.app.OnboardingStep())
	}
	for _, want := range []string{
		"带上已有的笔记",
		"导入的是副本，原来的文件不会被改动。",
		"导入文件夹",
		"选择…",
		"‹ 上一步",
		"开始使用 ↵",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 2 missing expected text %q; texts=%q", want, tt.Texts())
		}
	}

	clickAccessNode(t, tt, ui.RoleButton, "‹ 上一步")
	if fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected step 1 after clicking 上一步, got %d", fx.app.OnboardingStep())
	}

	// 5. Pressing Enter outside inputs advances Step 1 -> Step 2.
	// Click backdrop neutral area first to ensure button/input isn't taking Enter directly.
	tt.ClickAt(200, 200)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Enter on Step 1 to advance to Step 2, got %d", fx.app.OnboardingStep())
	}
}

func TestOnboardingStep2CopyOnlyFolderAndZipImportAndFinish(t *testing.T) {
	fx := newEmptyShellFixture(t)
	defer fx.cleanup()

	// Build a realistic Obsidian-style source folder with nested markdown + local PNG image.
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
	imgBytes := makeSamplePNG(t, 32, 24, color.RGBA{R: 59, G: 120, B: 231, A: 255})
	if err := os.WriteFile(nestedImg, imgBytes, 0o644); err != nil {
		t.Fatalf("write nested png: %v", err)
	}

	beforeRootHash := hashFileBytes(t, rootMD)
	beforeNestedHash := hashFileBytes(t, nestedMD)
	beforeImgHash := hashFileBytes(t, nestedImg)

	tt := newOnboardingTester(fx.app, true)
	clickAccessNode(t, tt, ui.RoleButton, "下一步 ↵")

	fx.app.SetOnboardingImportPicker(func() (string, error) {
		return srcDir, nil
	})
	clickAccessNode(t, tt, ui.RoleButton, "选择…")

	// Wait for background copy-import goroutine to finish and refresh AppState.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if len(fx.st.Snapshot().Notes) >= 2 {
			st := fx.app.onboardingUI()
			onboardingStateMu.Lock()
			done := !st.importing && st.importResult != nil
			onboardingStateMu.Unlock()
			if done {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	tt.Frame()

	// 1. Onboarding stays open on Step 2 after import so user sees summary before clicking 开始使用.
	if !fx.app.OnboardingOpen() || fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Onboarding to remain on Step 2 after import, open=%v step=%d",
			fx.app.OnboardingOpen(), fx.app.OnboardingStep())
	}

	// 2. Imported notes, folder, and image persisted into Mote DB.
	snap := fx.st.Snapshot()
	if len(snap.Notes) != 2 {
		t.Fatalf("expected 2 imported notes, got %d", len(snap.Notes))
	}
	if len(snap.Folders) < 1 {
		t.Fatalf("expected at least 1 imported folder, got %d", len(snap.Folders))
	}

	// 3. Inline summary and Quiet capsule Toast rendered clearly.
	if !tt.HasText("已导入 2 篇笔记") {
		t.Errorf("expected inline summary '已导入 2 篇笔记'; texts=%q", tt.Texts())
	}
	if !tt.HasText("导入完成") {
		t.Errorf("expected Quiet capsule Toast '导入完成'; texts=%q", tt.Texts())
	}

	// 4. Verify source folder files are 100% unmodified (strict copy-only import).
	if hashFileBytes(t, rootMD) != beforeRootHash ||
		hashFileBytes(t, nestedMD) != beforeNestedHash ||
		hashFileBytes(t, nestedImg) != beforeImgHash {
		t.Fatal("source markdown/image files were mutated during copy-only import")
	}

	// 5. Verify .zip archive import also works seamlessly on Step 2.
	zipPath := filepath.Join(t.TempDir(), "archive.zip")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	fw, err := zw.Create("from-zip.md")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	_, _ = fw.Write([]byte("# 来自 Zip 归档\n\n副本导入验证。\n"))
	_ = zw.Close()
	if err := os.WriteFile(zipPath, zbuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	beforeZipHash := hashFileBytes(t, zipPath)

	fx.app.SetOnboardingImportPicker(func() (string, error) {
		return zipPath, nil
	})
	clickAccessNode(t, tt, ui.RoleButton, "选择…")
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if len(fx.st.Snapshot().Notes) >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tt.Frame()
	if len(fx.st.Snapshot().Notes) != 3 {
		t.Fatalf("expected 3 total notes after .zip import, got %d", len(fx.st.Snapshot().Notes))
	}
	if hashFileBytes(t, zipPath) != beforeZipHash {
		t.Fatal("source .zip file was mutated during import")
	}

	// 6. Click "开始使用 ↵" completes Onboarding, persists OnboardingCompleted=true, enters Home.
	clickAccessNode(t, tt, ui.RoleButton, "开始使用 ↵")
	if fx.app.OnboardingOpen() {
		t.Fatal("expected Onboarding to close after clicking 开始使用 ↵")
	}
	if !fx.st.Prefs().OnboardingCompleted {
		t.Fatal("expected UIPrefs.OnboardingCompleted=true after finishing")
	}
	if disk := state.LoadUIPrefs(fx.dir); !disk.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted=true persisted to ui_prefs.json")
	}
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavHome {
		t.Fatalf("expected NavHome after finishing Onboarding, got %+v", cur)
	}
}

func TestOnboardingSkipAndReplayFromSettingsAbout(t *testing.T) {
	// Part A: Skip from Step 1 immediately persists OnboardingCompleted=true and closes overlay.
	empty := newEmptyShellFixture(t)
	defer empty.cleanup()

	ttEmpty := newOnboardingTester(empty.app, true)
	if !empty.app.OnboardingOpen() {
		t.Fatal("expected empty workspace to open Onboarding")
	}
	clickAccessNode(t, ttEmpty, ui.RoleButton, "跳过")
	if empty.app.OnboardingOpen() {
		t.Fatal("expected clicking 跳过 to close Onboarding")
	}
	if !empty.st.Prefs().OnboardingCompleted {
		t.Fatal("expected clicking 跳过 to set OnboardingCompleted=true")
	}
	if disk := state.LoadUIPrefs(empty.dir); !disk.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted=true persisted on skip")
	}

	// Part B: Non-empty workspace -> Settings -> 关于 -> "重新查看首次引导 (Onboarding)" replays Step 1
	// while temporarily closing Settings; finishing clears replay flag and allows replaying again.
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := newOnboardingTester(fx.app, true)
	if fx.app.OnboardingOpen() {
		t.Fatal("populated fixture should not start in Onboarding")
	}

	fx.app.OpenSettingsSection("about")
	tt.Frame()
	if !fx.app.SettingsOpen() {
		t.Fatal("expected Settings open on About section")
	}

	clickAccessNode(t, tt, ui.RoleButton, "重新查看首次引导 (Onboarding)")
	if fx.app.SettingsOpen() {
		t.Fatal("expected Settings closed while replaying full-screen Onboarding")
	}
	if !fx.app.OnboardingOpen() || fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected replayed Onboarding open at Step 1, open=%v step=%d",
			fx.app.OnboardingOpen(), fx.app.OnboardingStep())
	}
	if !tt.HasText("一个又快又安静的本地笔记应用。") {
		t.Fatalf("expected Step 1 hero rendered on replay; texts=%q", tt.Texts())
	}

	// Step through Enter -> Step 2 -> Enter -> Complete.
	tt.ClickAt(200, 200)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Step 2 on Enter during replay, got %d", fx.app.OnboardingStep())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingOpen() {
		t.Fatal("expected Enter on Step 2 to finish replay and close Onboarding")
	}
	if fx.app.replayOnboardingRequested() {
		t.Fatal("expected replay flag cleared after completing replayed Onboarding")
	}
	if !fx.st.Prefs().OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted=true persisted after replay completion")
	}

	// Replay a second time to verify clean state reset.
	fx.app.OpenSettingsSection("about")
	tt.Frame()
	clickAccessNode(t, tt, ui.RoleButton, "重新查看首次引导 (Onboarding)")
	if !fx.app.OnboardingOpen() || fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected second replay to open cleanly at Step 1, open=%v step=%d",
			fx.app.OnboardingOpen(), fx.app.OnboardingStep())
	}
}

func TestOnboardingVisualSnapshots(t *testing.T) {
	fx := newEmptyShellFixture(t)
	defer fx.cleanup()

	// Use clean "~/.mote" display override for authentic Quiet.md visual snapshot.
	fx.app.onboardingUI().dataDirOverride = "~/.mote"

	tt := newOnboardingTester(fx.app, true)
	saveOnboardingShot(t, "onboarding-step1", tt)

	// Verify centered frosted dark card pixel vs bright sky pixel contrast.
	img1 := tt.Image()
	skySample := img1.RGBAAt(640, 60)   // upper center bright blue sky
	cardSample := img1.RGBAAt(640, 480) // centered dark frosted card surface
	if skySample.B < 95 {
		t.Errorf("expected luminous blue sky in upper-center, got %+v", skySample)
	}
	if cardSample.R > 85 || cardSample.G > 85 || cardSample.B > 95 {
		t.Errorf("expected dark frosted card surface at center, got %+v", cardSample)
	}

	// Step 2 idle snapshot.
	clickAccessNode(t, tt, ui.RoleButton, "下一步 ↵")
	saveOnboardingShot(t, "onboarding-step2", tt)

	// Step 2 imported snapshot with inline summary + Quiet capsule Toast visible.
	srcDir := t.TempDir()
	subDir := filepath.Join(srcDir, "MyVault")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "hello.md"), []byte("# 欢迎来到 Mote\n\n![封面](cover.png)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subDir, "cover.png"), makeSamplePNG(t, 20, 20, color.RGBA{R: 52, G: 199, B: 89, A: 255}), 0o644)

	fx.app.SetOnboardingImportPicker(func() (string, error) { return srcDir, nil })
	clickAccessNode(t, tt, ui.RoleButton, "选择…")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		st := fx.app.onboardingUI()
		onboardingStateMu.Lock()
		ready := !st.importing && st.importResult != nil
		onboardingStateMu.Unlock()
		if ready {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	saveOnboardingShot(t, "onboarding-step2-imported", tt)

	// Also verify rendering when host app is in Light theme (cards must remain dark frosted).
	fx.app.OpenOnboarding()
	fx.app.onboardingUI().dataDirOverride = "~/.mote"
	ttLight := newOnboardingTester(fx.app, false)
	saveOnboardingShot(t, "onboarding-step1-light-host", ttLight)
}
