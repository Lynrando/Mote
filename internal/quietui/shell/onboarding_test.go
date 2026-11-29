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
	t.Setenv(config.EnvBootstrapConfig, filepath.Join(dir, "bootstrap.json"))
	t.Setenv("MOTE_DATA", "")
	t.Setenv("MOTE_DATA_DIR", "")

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

func TestOnboardingFirstRunDemoWorkspaceSeedingOnFinish(t *testing.T) {
	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()

	fx.app.SetSeedDemoOnFirstOnboarding(true)
	tt := newOnboardingTester(fx.app, false)
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected fresh first-run workspace to show Onboarding Step 1 even with demo seeding armed")
	}

	clickOnboardingButton(t, tt, "Next ↵")
	if !tt.HasText("Sample workspace") {
		t.Fatalf("expected 'Sample workspace' card on Step 2; texts=%v", tt.Texts())
	}

	clickOnboardingButton(t, tt, "Get started ↵")
	if fx.app.shouldShowOnboarding() {
		t.Fatal("expected onboarding to finish after Get started ↵")
	}
	if !fx.st.Prefs().OnboardingCompleted || !fx.st.Prefs().DemoSeeded {
		t.Fatalf("expected OnboardingCompleted=true and DemoSeeded=true, got %+v", fx.st.Prefs())
	}
	if len(fx.st.Snapshot().Notes) == 0 || len(fx.st.Snapshot().Databases) == 0 {
		t.Fatalf("expected demo notes and collection seeded on finish, got notes=%d dbs=%d",
			len(fx.st.Snapshot().Notes), len(fx.st.Snapshot().Databases))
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
		"A fast, quiet local workspace for your notes.",
		"Data folder",
		"Change…",
		"Quick Note",
		defaultHK,
		"Skip",
		"Next ↵",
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

	// 1. Data directory picker updates path pill, genuinely persists bootstrap config, and fires ToastSuccess.
	customDir := filepath.Join(t.TempDir(), "custom-mote-vault")
	fx.app.SetOnboardingDataDirPicker(func() (string, error) {
		return customDir, nil
	})
	clickOnboardingButton(t, tt, "Change…")
	if !tt.HasText("custom-mote-vault") {
		t.Fatalf("expected updated data directory pill 'custom-mote-vault'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Data folder updated") {
		t.Errorf("expected ToastSuccess 'Data folder updated'; texts=%v", tt.Texts())
	}
	if got := config.LoadBootstrapDataDir(); got != customDir {
		t.Fatalf("expected bootstrap data dir %q persisted, got %q", customDir, got)
	}
	loadedCfg, err := config.Load(nil)
	if err != nil {
		t.Fatalf("config.Load(nil) after onboarding data dir update: %v", err)
	}
	if loadedCfg.DataDir != customDir {
		t.Fatalf("expected config.Load(nil).DataDir = %q, got %q", customDir, loadedCfg.DataDir)
	}
	// Verify zero CLI/developer jargon appears in Onboarding chrome.
	for _, jargon := range []string{"--data", "CLI and MCP"} {
		if tt.HasText(jargon) {
			t.Errorf("Onboarding Step 1 must not show developer jargon %q; texts=%v", jargon, tt.Texts())
		}
	}

	// 2. Hotkey pill records & persists DesktopSettings.QuickNoteHotkey; Enter while recording does NOT advance.
	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	clickOnboardingButton(t, tt, defaultHK)
	if !tt.HasText("Press shortcut…") {
		t.Fatalf("expected hotkey recording state 'Press shortcut…'; texts=%v", tt.Texts())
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
	if !tt.HasText("Quick Note shortcut updated") {
		t.Errorf("expected ToastSuccess 'Quick Note shortcut updated'; texts=%v", tt.Texts())
	}

	// 3. Click "Next ↵" -> Step 2; click "Back" -> Step 1.
	clickOnboardingButton(t, tt, "Next ↵")
	if fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected Step 2 after clicking Next ↵, got %d", fx.app.OnboardingStep())
	}
	for _, want := range []string{
		"Bring your existing notes",
		"Originals stay untouched.",
		"Markdown folder",
		"Obsidian, Typora, or any folder of Markdown files",
		"Import folder…",
		"Back",
		"Get started ↵",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 2 missing expected text %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("Imports a copy without modifying your original files") {
		t.Errorf("expected verbose Step 2 helper paragraph removed; texts=%v", tt.Texts())
	}

	clickOnboardingButton(t, tt, "Back")
	if fx.app.OnboardingStep() != 1 {
		t.Fatalf("expected Step 1 after clicking Back, got %d", fx.app.OnboardingStep())
	}

	// 4. Pressing Enter on Step 1 advances to Step 2.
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
	clickOnboardingButton(t, tt, "Next ↵")

	fx.app.SetOnboardingImportPicker(func() (string, error) {
		return srcDir, nil
	})
	clickOnboardingButton(t, tt, "Import folder…")

	waitUntil(t, 4*time.Second, "copy-only folder import to finish", func() bool {
		st := fx.app.onboardingUI()
		onboardingStateMu.Lock()
		done := !st.importing && st.importResult != nil
		onboardingStateMu.Unlock()
		return done && len(fx.st.Snapshot().Notes) >= 2
	})
	tt.Frame()
	tt.Frame()

	// Must remain latched on Step 2 so user sees the live imported count badge before clicking Get started ↵.
	if !fx.app.shouldShowOnboarding() || fx.app.OnboardingStep() != 2 {
		t.Fatalf("expected onboarding latched on Step 2 after import, show=%v step=%d",
			fx.app.shouldShowOnboarding(), fx.app.OnboardingStep())
	}
	if !tt.HasText("2 imported") {
		t.Errorf("expected live imported count badge '2 imported'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Imported 2 notes") {
		t.Errorf("expected detailed import summary 'Imported 2 notes'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Import complete") {
		t.Errorf("expected ToastSuccess 'Import complete'; texts=%v", tt.Texts())
	}
	if tt.HasText("(original files untouched)") {
		t.Errorf("expected duplicate '(original files untouched)' copy removed; texts=%v", tt.Texts())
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
	clickOnboardingButton(t, tt, "Import folder…")
	waitUntil(t, 4*time.Second, "zip archive import to finish", func() bool {
		return len(fx.st.Snapshot().Notes) >= 3
	})
	tt.Frame()
	if hashFileSHA256(t, zipPath) != beforeZip {
		t.Fatal("source .zip file was mutated during import")
	}

	// Finish onboarding -> persists OnboardingCompleted=true and transitions smoothly into Home.
	clickOnboardingButton(t, tt, "Get started ↵")
	if fx.app.shouldShowOnboarding() {
		t.Fatal("expected onboarding to close after clicking Get started ↵")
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
	// 1. Clicking "Skip" immediately dismisses onboarding and persists OnboardingCompleted=true.
	empty := newEmptyOnboardingFixture(t)
	defer empty.cleanup()

	ttEmpty := newOnboardingTester(empty.app, true)
	clickOnboardingButton(t, ttEmpty, "Skip")
	if empty.app.shouldShowOnboarding() {
		t.Fatal("expected Skip to close onboarding")
	}
	if !empty.st.Prefs().OnboardingCompleted {
		t.Fatal("expected Skip to persist OnboardingCompleted=true")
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
	if !tt.HasText("A fast, quiet local workspace for your notes.") {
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

	// 1. Step 1 under Light Apple Glass theme (airy frost backdrop + pure white glass cards).
	ttLight := newOnboardingTester(fx.app, false)
	saveOnboardingShot(t, "quiet-onboarding-step1-light-host", ttLight)

	img1 := ttLight.Image()
	if img1.Bounds().Dx() != 1440 || img1.Bounds().Dy() != 900 {
		t.Fatalf("expected 1440x900 render, got %v", img1.Bounds())
	}
	skySample := img1.RGBAAt(720, 64)
	cardSample := img1.RGBAAt(720, 500)
	if skySample.R < 200 || skySample.G < 210 || skySample.B < 225 {
		t.Errorf("expected airy light frost backdrop at (720,64), got %+v", skySample)
	}
	if cardSample.R < 230 || cardSample.G < 230 || cardSample.B < 235 {
		t.Errorf("expected luminous white glass card at (720,500), got %+v", cardSample)
	}

	// 2. Step 2 idle render.
	clickOnboardingButton(t, ttLight, "Next ↵")
	saveOnboardingShot(t, "quiet-onboarding-step2-idle", ttLight)

	// 3. Step 2 post-import render with live count badge + summary + Toast.
	srcDir := t.TempDir()
	vaultDir := filepath.Join(srcDir, "MyVault")
	subDir := filepath.Join(vaultDir, "Notes")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "hello.md"), []byte("# 欢迎来到 Mote\n\n![封面](cover.png)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subDir, "cover.png"), makeSamplePNG(t, 20, 20, color.RGBA{R: 52, G: 199, B: 89, A: 255}), 0o644)

	fx.app.SetOnboardingImportPicker(func() (string, error) { return vaultDir, nil })
	clickOnboardingButton(t, ttLight, "Import folder…")
	waitUntil(t, 4*time.Second, "snapshot import complete", func() bool {
		st := fx.app.onboardingUI()
		onboardingStateMu.Lock()
		ready := !st.importing && st.importResult != nil
		onboardingStateMu.Unlock()
		return ready
	})
	ttLight.Frame()
	if !ttLight.HasText("Import complete") {
		t.Errorf("expected Toaster 'Import complete' visible above onboarding; texts=%v", ttLight.Texts())
	}
	saveOnboardingShot(t, "quiet-onboarding-step2-imported", ttLight)
}

func TestOnboardingStep1ZeroVerticalJumpOnInlineToggle(t *testing.T) {
	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()

	tt := newOnboardingTester(fx.app, false)

	findBtnY := func(name string) float32 {
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == name {
				return acc.Bounds.Y
			}
		}
		t.Fatalf("button %q not found in accessibility tree", name)
		return 0
	}

	changeYBefore := findBtnY("Change…")

	// Toggle Quick Note hotkey recorder open -> expands footer hint inside Card 2.
	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	clickOnboardingButton(t, tt, defaultHK)
	if !tt.HasText("Press shortcut…") {
		t.Fatalf("expected hotkey recording state open; texts=%v", tt.Texts())
	}
	changeYWhileRecording := findBtnY("Change…")
	if changeYWhileRecording != changeYBefore {
		t.Fatalf("Onboarding Step 1 jumped vertically when opening hotkey recorder: Change… Y %.2f -> %.2f",
			changeYBefore, changeYWhileRecording)
	}

	// Cancel hotkey recording and open inline Data Folder editor -> header & top card must not jump.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	st := fx.app.onboardingUI()
	onboardingStateMu.Lock()
	st.editingDataDir = true
	st.dataDirDraft = fx.dir
	onboardingStateMu.Unlock()
	tt.Frame()
	tt.Frame()

	changeYWhileEditingDir := findBtnY("Change…")
	if changeYWhileEditingDir != changeYBefore {
		t.Fatalf("Onboarding Step 1 jumped vertically when opening inline folder editor: Change… Y %.2f -> %.2f",
			changeYBefore, changeYWhileEditingDir)
	}
}
