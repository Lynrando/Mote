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
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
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
	if !tt.HasText("Demo workspace") {
		t.Fatalf("expected 'Demo workspace' card on Step 2; texts=%v", tt.Texts())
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
		"A fast, calm local workspace for your notes.",
		"Sync folder",
		"Choose…",
		"Quick Note",
		defaultHK,
		"Skip",
		"Next ↵",
	} {
		if !tt.HasText(want) {
			t.Errorf("Step 1 missing expected text %q; texts=%v", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"Local only", ".mote"} {
		if tt.HasText(hidden) {
			t.Errorf("Step 1 should not expose %q; texts=%v", hidden, tt.Texts())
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

	// 1. Sync folder picker opens inline E2EE passphrase setup, persists <data_dir>/sync.json + encrypted manifest, and fires ToastSuccess.
	customSyncDir := filepath.Join(t.TempDir(), "custom-mote-sync")
	fx.app.SetOnboardingSyncDirPicker(func() (string, error) {
		return customSyncDir, nil
	})
	clickOnboardingButton(t, tt, "Choose…")
	if !tt.HasText("Set sync passphrase") || !tt.HasText("Enable encrypted sync") {
		t.Fatalf("expected inline E2EE passphrase setup in Onboarding Step 1; texts=%v", tt.Texts())
	}
	// Bare Enter while passphrase form is open must NOT jump prematurely to Step 2.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fx.app.OnboardingStep() != 1 {
		t.Fatal("pressing Enter while sync passphrase setup is open must NOT advance to Step 2")
	}

	// Type directly WITHOUT clicking the input first to verify 1-step design.WithAutoFocus!
	tt.Type("onboarding-e2ee-pass-2026")
	tt.Frame()
	if err := tt.Click("Confirm passphrase"); err != nil {
		t.Fatalf("focus Confirm passphrase: %v", err)
	}
	tt.Type("onboarding-e2ee-pass-2026")
	tt.Frame()
	clickOnboardingButton(t, tt, "Enable encrypted sync")

	if !tt.HasText("custom-mote-sync") {
		t.Fatalf("expected updated sync folder pill 'custom-mote-sync'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Sync folder updated") {
		t.Errorf("expected ToastSuccess 'Sync folder updated'; texts=%v", tt.Texts())
	}
	if !tt.HasText("Save your recovery key") || !tt.HasText("Copy") || !tt.HasText("Save file…") || !tt.HasText("I've saved it") {
		t.Errorf("expected full Recovery Key card (Copy + Save file… + I've saved it) on Onboarding Step 1; texts=%v", tt.Texts())
	}
	if !tt.HasText("Change…") || !tt.HasText("Clear") {
		t.Errorf("expected Change… and Clear buttons once sync folder selected; texts=%v", tt.Texts())
	}
	syncCfg := config.LoadSyncConfig(fx.dir)
	if !syncCfg.Enabled || !config.SameDataDirPath(syncCfg.SyncDir, customSyncDir) {
		t.Fatalf("expected <data_dir>/sync.json enabled=%v sync_dir=%q, want enabled=true sync_dir=%q", syncCfg.Enabled, syncCfg.SyncDir, customSyncDir)
	}
	if _, err := os.Stat(filepath.Join(customSyncDir, "mote.db")); !os.IsNotExist(err) {
		t.Fatalf("sync folder MUST NEVER contain mote.db, stat err=%v", err)
	}
	// Verify zero CLI/developer jargon appears in Onboarding chrome.
	for _, jargon := range []string{"--data", "CLI and MCP", "OpLog", "SQLite", "HLC"} {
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
	if tt.HasText("Import complete") {
		t.Errorf("expected single inline import summary without duplicate ToastSuccess; texts=%v", tt.Texts())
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
	if !tt.HasText("A fast, calm local workspace for your notes.") {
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

	// Use clean local-only default state for authentic visual verification.
	fx.app.onboardingUI().syncDirOverride = ""

	// 1. Step 1 under Light Apple Glass theme (airy frost backdrop + pure white glass cards).
	ttLight := newOnboardingTester(fx.app, false)
	saveOnboardingShot(t, "calm-onboarding-step1-light-host", ttLight)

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
	saveOnboardingShot(t, "calm-onboarding-step2-idle", ttLight)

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
	if !ttLight.HasText("1 imported") {
		t.Errorf("expected inline '1 imported' summary visible on Step 2; texts=%v", ttLight.Texts())
	}
	saveOnboardingShot(t, "calm-onboarding-step2-imported", ttLight)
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

	changeYBefore := findBtnY("Choose…")

	// Toggle Quick Note hotkey recorder open -> expands footer hint inside Card 2.
	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	clickOnboardingButton(t, tt, defaultHK)
	if !tt.HasText("Press shortcut…") {
		t.Fatalf("expected hotkey recording state open; texts=%v", tt.Texts())
	}
	changeYWhileRecording := findBtnY("Choose…")
	if changeYWhileRecording != changeYBefore {
		t.Fatalf("Onboarding Step 1 jumped vertically when opening hotkey recorder: Choose… Y %.2f -> %.2f",
			changeYBefore, changeYWhileRecording)
	}

	// Cancel hotkey recording and open inline Sync Folder editor -> header & top card must not jump.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	st := fx.app.onboardingUI()
	onboardingStateMu.Lock()
	st.editingSyncDir = true
	st.syncDirDraft = fx.dir
	onboardingStateMu.Unlock()
	tt.Frame()
	tt.Frame()

	changeYWhileEditingDir := findBtnY("Choose…")
	if changeYWhileEditingDir != changeYBefore {
		t.Fatalf("Onboarding Step 1 jumped vertically when opening inline folder editor: Choose… Y %.2f -> %.2f",
			changeYBefore, changeYWhileEditingDir)
	}
}

func TestOnboardingAppearanceSwitcherLiveAndVisualModes(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	fx := newEmptyOnboardingFixture(t)
	defer fx.cleanup()
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)

	tt := newOnboardingTester(fx.app, false)
	saveOnboardingShot(t, "onboarding-step1-glass-light", tt)

	// Switch live to Crafted Minimal right from Step 1.
	clickOnboardingButton(t, tt, "Crafted Minimal")
	if theme.Surface() != theme.SurfaceMinimal {
		t.Fatalf("expected SurfaceMinimal after clicking Crafted Minimal, got %v", theme.Surface())
	}
	saveOnboardingShot(t, "onboarding-step1-minimal-light", tt)

	// Switch live to Dark theme right from Step 1.
	clickOnboardingButton(t, tt, "Dark")
	if contracts.ParseThemeMode(string(fx.st.Prefs().ThemeMode)) != contracts.ThemeDark {
		t.Fatalf("expected ThemeDark after clicking Dark, got %q", fx.st.Prefs().ThemeMode)
	}
	ttDark := newOnboardingTester(fx.app, true)
	saveOnboardingShot(t, "onboarding-step1-minimal-dark", ttDark)

	// Switch back to Apple Glass under Dark mode.
	clickOnboardingButton(t, ttDark, "Apple Glass")
	if theme.Surface() != theme.SurfaceGlass {
		t.Fatalf("expected SurfaceGlass after clicking Apple Glass, got %v", theme.Surface())
	}
	saveOnboardingShot(t, "onboarding-step1-glass-dark", ttDark)

	// Also capture Step 2 in Dark mode.
	clickOnboardingButton(t, ttDark, "Next ↵")
	saveOnboardingShot(t, "onboarding-step2-glass-dark", ttDark)
}
