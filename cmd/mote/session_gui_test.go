//go:build !cli

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func isolateDesktopTestEnv(t *testing.T) (homeDir, bootPath string) {
	t.Helper()
	homeDir = filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatalf("mkdir fake home: %v", err)
	}
	bootPath = filepath.Join(t.TempDir(), "app-support", "bootstrap.json")
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv(config.EnvBootstrapConfig, bootPath)
	t.Setenv("MOTE_DATA", "")
	t.Setenv("MOTE_DATA_DIR", "")
	t.Setenv("MOTE_SERVER", "")
	t.Setenv("MOTE_TOKEN", "")
	t.Setenv("MOTE_QUICKNOTE_HOTKEY", "")
	return homeDir, bootPath
}

func discardTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newSessionTester(sess *desktopSession) *ui.Tester {
	tt := ui.NewTesterWith(sess.app.MainView, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	tt.Frame()
	tt.Frame()
	return tt
}

func runCLITest(t *testing.T, args ...string) string {
	t.Helper()
	var out, errBuf bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errBuf,
		StdinIsTTY: true,
	}
	if err := runner.Run(context.Background(), args); err != nil {
		t.Fatalf("cli %v failed: %v (stderr=%s)", args, err, errBuf.String())
	}
	return out.String()
}

func waitForNoteInSnapshot(t *testing.T, st *state.AppState, wantTitle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, n := range st.Snapshot().Notes {
			if n.Title == wantTitle {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	var got []string
	for _, n := range st.Snapshot().Notes {
		got = append(got, n.Title)
	}
	t.Fatalf("timed out waiting for note %q in AppState snapshot; got=%v", wantTitle, got)
}

func TestDesktopSessionCleanFirstRunDeferredCustomFolderAndNoRepeatOnboarding(t *testing.T) {
	homeDir, bootPath := isolateDesktopTestEnv(t)
	defaultMoteDir := filepath.Join(homeDir, ".mote")

	// 1. Clean first run: Onboarding Step 1 opens WITHOUT creating ~/.mote or bootstrap.json on disk.
	sess1, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession #1: %v", err)
	}
	defer sess1.Close()

	if !sess1.app.IsWorkspaceDeferred() {
		t.Fatal("expected clean first run to start in deferred workspace mode")
	}
	if sess1.DataDir() != "" {
		t.Fatalf("expected deferred session DataDir empty, got %q", sess1.DataDir())
	}

	tt1 := newSessionTester(sess1)
	if sess1.app.OnboardingStep() != 1 {
		t.Fatalf("expected Onboarding Step 1, got %d", sess1.app.OnboardingStep())
	}
	if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote NOT created before folder confirmation, stat err=%v", err)
	}
	if _, err := os.Stat(bootPath); !os.IsNotExist(err) {
		t.Fatalf("expected bootstrap.json NOT created before folder confirmation, stat err=%v", err)
	}

	// 2. Pick intermediate folder A, then change mind to folder B — neither should be polluted on disk yet.
	vaultA := filepath.Join(t.TempDir(), "vault-a")
	vaultB := filepath.Join(t.TempDir(), "vault-b")
	pickSeq := []string{vaultA, vaultB}
	pickIdx := 0
	sess1.app.SetOnboardingDataDirPicker(func() (string, error) {
		dir := pickSeq[pickIdx]
		pickIdx++
		return dir, nil
	})

	if err := tt1.Click("Change…"); err != nil {
		t.Fatalf("click Change… (vault-a): %v", err)
	}
	tt1.Frame()
	if err := tt1.Click("Change…"); err != nil {
		t.Fatalf("click Change… (vault-b): %v", err)
	}
	tt1.Frame()
	tt1.Frame()

	if !tt1.HasText("vault-b") {
		t.Fatalf("expected Step 1 pill to show vault-b; texts=%v", tt1.Texts())
	}
	if tt1.HasText("takes effect on next launch") {
		t.Fatalf("live onboarding must NOT tell user to restart; texts=%v", tt1.Texts())
	}
	for _, untouched := range []string{defaultMoteDir, vaultA, filepath.Join(vaultB, "mote.db")} {
		if _, err := os.Stat(untouched); !os.IsNotExist(err) {
			t.Fatalf("expected %s untouched before clicking Next, stat err=%v", untouched, err)
		}
	}

	// 3. Record custom Quick Note shortcut on Step 1 while still deferred (zero ~/.mote created).
	defaultHK := "⌥ Space"
	if runtime.GOOS != "darwin" {
		defaultHK = "Alt Space"
	}
	if err := tt1.Click(defaultHK); err != nil {
		t.Fatalf("click hotkey button %q: %v", defaultHK, err)
	}
	tt1.Frame()
	tt1.Key(ui.Alt|ui.Shift, ui.KeyQ)
	tt1.Frame()
	tt1.Frame()
	if got := sess1.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("staged hotkey = %q, want Alt+Shift+Q", got)
	}
	if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
		t.Fatalf("recording hotkey while deferred must NOT create ~/.mote, stat err=%v", err)
	}

	// 4. Advance to Step 2 ("Next ↵") -> activates vault-b LIVE without restarting!
	if err := tt1.Click("Next ↵"); err != nil {
		t.Fatalf("click Next ↵: %v", err)
	}
	tt1.Frame()
	tt1.Frame()

	if sess1.app.OnboardingStep() != 2 {
		t.Fatalf("expected Step 2 after Next ↵, got %d", sess1.app.OnboardingStep())
	}
	if !config.SameDataDirPath(sess1.DataDir(), vaultB) {
		t.Fatalf("active DataDir = %q, want %q", sess1.DataDir(), vaultB)
	}
	if got := config.LoadBootstrapDataDir(); !config.SameDataDirPath(got, vaultB) {
		t.Fatalf("bootstrap data_dir = %q, want %q", got, vaultB)
	}
	if _, err := os.Stat(filepath.Join(vaultB, "mote.db")); err != nil {
		t.Fatalf("expected vault-b/mote.db initialized live: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultB, "server.json")); err != nil {
		t.Fatalf("expected vault-b/server.json written live: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultB, "desktop.json")); err != nil {
		t.Fatalf("expected vault-b/desktop.json written with staged hotkey: %v", err)
	}
	if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote STILL absent after activating vault-b, stat err=%v", err)
	}
	if _, err := os.Stat(vaultA); !os.IsNotExist(err) {
		t.Fatalf("expected abandoned vault-a STILL absent, stat err=%v", err)
	}

	// 5. On Step 2, import a Markdown folder AND finish with Sample workspace ON -> writes into vault-b!
	importSrc := t.TempDir()
	if err := os.WriteFile(filepath.Join(importSrc, "from-obsidian.md"), []byte("# Imported Vault Note\n\nBody text.\n"), 0o644); err != nil {
		t.Fatalf("write import md: %v", err)
	}
	sess1.app.SetOnboardingImportPicker(func() (string, error) {
		return importSrc, nil
	})
	if err := tt1.Click("Import folder…"); err != nil {
		t.Fatalf("click Import folder…: %v", err)
	}
	waitForNoteInSnapshot(t, sess1.appState, "from-obsidian", 3*time.Second)
	tt1.Frame()
	tt1.Frame()

	if err := tt1.Click("Get started ↵"); err != nil {
		t.Fatalf("click Get started ↵: %v", err)
	}
	tt1.Frame()
	tt1.Frame()

	if sess1.app.OnboardingStep() != 0 {
		t.Fatalf("expected Onboarding finished immediately without restart, got step %d", sess1.app.OnboardingStep())
	}
	diskPrefs := state.LoadUIPrefs(vaultB)
	if !diskPrefs.OnboardingCompleted || !diskPrefs.DemoSeeded {
		t.Fatalf("expected vault-b ui_prefs.json OnboardingCompleted=true & DemoSeeded=true, got %+v", diskPrefs)
	}
	if !tt1.HasText("Welcome to Mote") || !tt1.HasText("Imported Vault Note") {
		t.Fatalf("expected live workspace in vault-b to show both Welcome to Mote and Imported Vault Note; texts=%v", tt1.Texts())
	}
	if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote STILL absent after completing onboarding, stat err=%v", err)
	}

	// 6. Simulate quitting and relaunching Mote -> opens vault-b directly, NEVER re-entering Onboarding!
	sess1.Close()
	if _, err := os.Stat(filepath.Join(vaultB, "server.json")); !os.IsNotExist(err) {
		t.Fatalf("expected vault-b/server.json cleaned up on shutdown, stat err=%v", err)
	}

	sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession #2 (relaunch): %v", err)
	}
	defer sess2.Close()

	tt2 := newSessionTester(sess2)
	if sess2.app.OnboardingStep() != 0 {
		t.Fatalf("second launch MUST NOT re-enter Onboarding, got step %d", sess2.app.OnboardingStep())
	}
	if !config.SameDataDirPath(sess2.DataDir(), vaultB) {
		t.Fatalf("second launch DataDir = %q, want %q", sess2.DataDir(), vaultB)
	}
	if got := sess2.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("second launch QuickNoteHotkey = %q, want Alt+Shift+Q", got)
	}
	if !tt2.HasText("Welcome to Mote") || !tt2.HasText("Imported Vault Note") {
		t.Fatalf("second launch missing persisted notes from vault-b; texts=%v", tt2.Texts())
	}
	if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote STILL absent after second launch, stat err=%v", err)
	}
}

func TestDesktopSessionQuitOnStep1AndSkipEmptyFolder(t *testing.T) {
	// Subtest A: Quitting on Step 1 before confirmation creates zero files in ~/.mote or bootstrap.json.
	t.Run("QuitOnStep1LeavesNoSideEffects", func(t *testing.T) {
		homeDir, bootPath := isolateDesktopTestEnv(t)
		defaultMoteDir := filepath.Join(homeDir, ".mote")

		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		_ = newSessionTester(sess)
		sess.Close()

		if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
			t.Fatalf("expected ~/.mote absent after quitting on Step 1, stat err=%v", err)
		}
		if _, err := os.Stat(bootPath); !os.IsNotExist(err) {
			t.Fatalf("expected bootstrap.json absent after quitting on Step 1, stat err=%v", err)
		}
	})

	// Subtest B: Choosing custom folder and clicking Skip opens empty workspace and stays empty on relaunch without Onboarding.
	t.Run("SkipCustomFolderDoesNotReenterOnboardingOrSeedDemo", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		defaultMoteDir := filepath.Join(homeDir, ".mote")
		emptyVault := filepath.Join(t.TempDir(), "empty-vault")

		sess1, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession #1: %v", err)
		}
		sess1.app.SetOnboardingDataDirPicker(func() (string, error) {
			return emptyVault, nil
		})
		tt1 := newSessionTester(sess1)
		if err := tt1.Click("Change…"); err != nil {
			t.Fatalf("click Change…: %v", err)
		}
		tt1.Frame()
		if err := tt1.Click("Skip"); err != nil {
			t.Fatalf("click Skip: %v", err)
		}
		tt1.Frame()
		tt1.Frame()

		if sess1.app.OnboardingStep() != 0 {
			t.Fatalf("expected Skip to exit onboarding, got step %d", sess1.app.OnboardingStep())
		}
		if len(sess1.appState.Snapshot().Notes) != 0 {
			t.Fatalf("expected Skip to leave empty vault clean (0 notes), got %d", len(sess1.appState.Snapshot().Notes))
		}
		if _, err := os.Stat(defaultMoteDir); !os.IsNotExist(err) {
			t.Fatalf("expected ~/.mote absent after Skip on custom folder, stat err=%v", err)
		}
		sess1.Close()

		// Relaunch: still empty, still NO onboarding, still NO demo auto-seeded!
		sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession #2: %v", err)
		}
		defer sess2.Close()

		_ = newSessionTester(sess2)
		if sess2.app.OnboardingStep() != 0 {
			t.Fatalf("relaunch on skipped empty vault MUST NOT re-enter Onboarding, got step %d", sess2.app.OnboardingStep())
		}
		if len(sess2.appState.Snapshot().Notes) != 0 {
			t.Fatalf("relaunch on skipped empty vault must NOT auto-seed demo notes, got %d", len(sess2.appState.Snapshot().Notes))
		}
	})
}

func TestDesktopSessionExistingWorkspacePreservation(t *testing.T) {
	// Subtest A: Selecting an existing populated vault during Onboarding preserves notes & skips Sample workspace seeding.
	t.Run("OnboardingPicksExistingPopulatedVault", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		existingVault := filepath.Join(t.TempDir(), "existing-vault")

		// Seed existing-vault offline via CLI --direct --data and save custom desktop hotkey.
		runCLITest(t, "--direct", "--data", existingVault, "add", "--title", "Preserved Vault Note", "Do not overwrite.")
		existingCfg := config.Defaults()
		existingCfg.DataDir = existingVault
		_ = existingCfg.Finalize()
		existingSettings := config.NewDesktopSettingsStore(existingCfg)
		hk := "Ctrl+Alt+N"
		if _, err := existingSettings.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &hk}); err != nil {
			t.Fatalf("seed existing desktop.json: %v", err)
		}

		// Clean first run with no bootstrap.json picks existing-vault.
		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		defer sess.Close()

		sess.app.SetOnboardingDataDirPicker(func() (string, error) {
			return existingVault, nil
		})
		tt := newSessionTester(sess)
		if err := tt.Click("Change…"); err != nil {
			t.Fatalf("click Change…: %v", err)
		}
		tt.Frame()
		if !tt.HasText("Existing workspace detected — ready to open.") {
			t.Fatalf("expected existing workspace indicator; texts=%v", tt.Texts())
		}

		if err := tt.Click("Next ↵"); err != nil {
			t.Fatalf("click Next ↵: %v", err)
		}
		tt.Frame()
		tt.Frame()
		if tt.HasText("Sample workspace") {
			t.Fatalf("existing populated vault must NOT offer Sample workspace seeding; texts=%v", tt.Texts())
		}
		if got := sess.settings.Get().QuickNoteHotkey; got != "Ctrl+Alt+N" {
			t.Fatalf("expected existing vault hotkey Ctrl+Alt+N preserved, got %q", got)
		}

		if err := tt.Click("Get started ↵"); err != nil {
			t.Fatalf("click Get started ↵: %v", err)
		}
		tt.Frame()
		tt.Frame()

		notes := sess.appState.Snapshot().Notes
		if len(notes) != 1 || notes[0].Title != "Preserved Vault Note" {
			t.Fatalf("expected only Preserved Vault Note without demo pollution, got %+v", notes)
		}
		if _, err := os.Stat(filepath.Join(homeDir, ".mote")); !os.IsNotExist(err) {
			t.Fatalf("expected ~/.mote absent when picking existing vault")
		}
	})

	// Subtest B: Pre-existing ~/.mote without bootstrap.json opens immediately without onboarding.
	t.Run("PreexistingDefaultDotMoteOpensDirectly", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		defaultMoteDir := filepath.Join(homeDir, ".mote")
		runCLITest(t, "--direct", "--data", defaultMoteDir, "add", "--title", "Existing Default Note", "Legacy user data.")

		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		defer sess.Close()

		if sess.app.IsWorkspaceDeferred() {
			t.Fatal("existing ~/.mote must NOT defer startup")
		}
		tt := newSessionTester(sess)
		if sess.app.OnboardingStep() != 0 {
			t.Fatalf("populated ~/.mote must NOT show Onboarding, got step %d", sess.app.OnboardingStep())
		}
		if !tt.HasText("Existing Default Note") {
			t.Fatalf("expected Existing Default Note visible immediately; texts=%v", tt.Texts())
		}
	})
}

func TestDesktopSessionSettingsLiveSwitchRollbackAndCLILiveSync(t *testing.T) {
	isolateDesktopTestEnv(t)
	vault1 := filepath.Join(t.TempDir(), "vault-one")
	vault2 := filepath.Join(t.TempDir(), "vault-two")
	isolatedOther := filepath.Join(t.TempDir(), "isolated-other")

	// Start with vault-one already onboarded via bootstrap.json.
	if _, err := config.SaveBootstrapDataDir(vault1); err != nil {
		t.Fatalf("SaveBootstrapDataDir(vault1): %v", err)
	}
	if err := state.SaveUIPrefs(vault1, state.UIPrefs{
		OnboardingCompleted: true,
		DemoSeeded:          true,
	}); err != nil {
		t.Fatalf("SaveUIPrefs(vault1): %v", err)
	}

	sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession: %v", err)
	}
	defer sess.Close()
	sess.Start()

	pinnedClosedCount := 0
	sess.SetClosePinnedWindows(func() {
		pinnedClosedCount++
	})

	if _, err := sess.appState.NoteOps().CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:   "Vault One Note",
		Content: "Initial note in vault one.",
	}); err != nil {
		t.Fatalf("CreateNote(vault1): %v", err)
	}
	_ = sess.appState.Refresh(context.Background())

	tt := newSessionTester(sess)
	if !tt.HasText("Vault One Note") {
		t.Fatalf("expected Vault One Note rendered; texts=%v", tt.Texts())
	}

	// 1. CLI default invocation (NO --data, NO --server) follows bootstrap.json -> vault-one/server.json -> LIVE UI sync!
	runCLITest(t, "add", "--title", "CLI Live Default", "Created via bootstrap discovery")
	waitForNoteInSnapshot(t, sess.appState, "CLI Live Default", 3*time.Second)
	tt.Frame()
	if !tt.HasText("CLI Live Default") {
		t.Fatalf("expected CLI Live Default synced live into MainView; texts=%v", tt.Texts())
	}

	// 2. CLI with explicit --data <active-vault> ALSO discovers <active-vault>/server.json -> LIVE UI sync!
	runCLITest(t, "--data", vault1, "add", "--title", "CLI Live ExplicitData", "Created via --data server discovery")
	waitForNoteInSnapshot(t, sess.appState, "CLI Live ExplicitData", 3*time.Second)
	tt.Frame()
	if !tt.HasText("CLI Live ExplicitData") {
		t.Fatalf("expected CLI Live ExplicitData synced live into MainView; texts=%v", tt.Texts())
	}

	// 3. CLI with --data <other-dir> stays strictly isolated and never leaks into active vault-one.
	runCLITest(t, "--data", isolatedOther, "add", "--title", "Other Vault Isolated", "Must stay isolated")
	time.Sleep(80 * time.Millisecond)
	for _, n := range sess.appState.Snapshot().Notes {
		if n.Title == "Other Vault Isolated" {
			t.Fatal("CLI write to isolatedOther leaked into active vault-one")
		}
	}

	// 4. Settings error rollback: picking a regular file fails gracefully and preserves vault-one & bootstrap.json.
	badPath := filepath.Join(t.TempDir(), "not-a-folder.txt")
	if err := os.WriteFile(badPath, []byte("file"), 0o644); err != nil {
		t.Fatalf("write badPath: %v", err)
	}
	sess.app.OpenSettings()
	tt.Frame()
	tt.Frame()

	sess.app.SetSettingsDataDirPicker(func() (string, error) {
		return badPath, nil
	})
	if err := tt.Click("Change…"); err != nil {
		t.Fatalf("click Settings Change… (badPath): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Failed to switch data folder") {
		t.Fatalf("expected ToastError 'Failed to switch data folder'; texts=%v", tt.Texts())
	}
	if !config.SameDataDirPath(sess.DataDir(), vault1) {
		t.Fatalf("failed switch must keep vault1 active, got %q", sess.DataDir())
	}
	if got := config.LoadBootstrapDataDir(); !config.SameDataDirPath(got, vault1) {
		t.Fatalf("failed switch must keep bootstrap on vault1, got %q", got)
	}

	// 5. Settings live hot-swap to vault-two: zero restart, closes pinned windows, swaps server.json, opens Home!
	sess.app.SetSettingsDataDirPicker(func() (string, error) {
		return vault2, nil
	})
	if err := tt.Click("Change…"); err != nil {
		t.Fatalf("click Settings Change… (vault2): %v", err)
	}
	tt.Frame()
	tt.Frame()

	if pinnedClosedCount != 1 {
		t.Fatalf("expected old pinned windows closed once on switch, got %d", pinnedClosedCount)
	}
	if !config.SameDataDirPath(sess.DataDir(), vault2) {
		t.Fatalf("active DataDir after live switch = %q, want %q", sess.DataDir(), vault2)
	}
	if got := config.LoadBootstrapDataDir(); !config.SameDataDirPath(got, vault2) {
		t.Fatalf("bootstrap after live switch = %q, want %q", got, vault2)
	}
	if _, err := os.Stat(filepath.Join(vault1, "server.json")); !os.IsNotExist(err) {
		t.Fatalf("expected old vault1/server.json removed after live switch, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(vault2, "server.json")); err != nil {
		t.Fatalf("expected new vault2/server.json created after live switch: %v", err)
	}
	if sess.app.OnboardingStep() != 0 {
		t.Fatalf("switching to empty folder from Settings must NOT open Onboarding, got step %d", sess.app.OnboardingStep())
	}
	if tt.HasText("Takes effect next time Mote opens") {
		t.Fatalf("live switch must NOT display restart message; texts=%v", tt.Texts())
	}
	if tt.HasText("Vault One Note") {
		t.Fatalf("old vault-one notes must no longer appear after live switch to vault-two; texts=%v", tt.Texts())
	}

	// 6. CLI default invocation now automatically targets vault-two and syncs live into the running Desktop UI!
	runCLITest(t, "add", "--title", "CLI Live Vault Two", "Synced after live Settings switch")
	waitForNoteInSnapshot(t, sess.appState, "CLI Live Vault Two", 3*time.Second)
	tt.Frame()
	if !tt.HasText("CLI Live Vault Two") {
		t.Fatalf("expected CLI Live Vault Two rendered live in vault-two MainView; texts=%v", tt.Texts())
	}

	// 7. Relaunch opens directly into vault-two with CLI Live Vault Two and NO Onboarding.
	sess.Close()
	sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession relaunch vault2: %v", err)
	}
	defer sess2.Close()

	tt2 := newSessionTester(sess2)
	if sess2.app.OnboardingStep() != 0 {
		t.Fatalf("relaunch on vault2 must NOT enter Onboarding, got step %d", sess2.app.OnboardingStep())
	}
	if !tt2.HasText("CLI Live Vault Two") {
		t.Fatalf("relaunch missing CLI Live Vault Two; texts=%v", tt2.Texts())
	}
}

func TestDesktopSessionOnboardingBackReswitchAndDeferredExternalMDSave(t *testing.T) {
	t.Run("BackFromStep2ReswitchesWorkspaceLive", func(t *testing.T) {
		isolateDesktopTestEnv(t)
		vault1 := filepath.Join(t.TempDir(), "step1-vault")
		vault2 := filepath.Join(t.TempDir(), "step1-back-vault")

		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		defer sess.Close()

		picks := []string{vault1, vault2}
		idx := 0
		sess.app.SetOnboardingDataDirPicker(func() (string, error) {
			d := picks[idx]
			idx++
			return d, nil
		})

		tt := newSessionTester(sess)
		if err := tt.Click("Change…"); err != nil {
			t.Fatalf("pick vault1: %v", err)
		}
		tt.Frame()
		if err := tt.Click("Next ↵"); err != nil {
			t.Fatalf("advance to Step 2: %v", err)
		}
		tt.Frame()
		if !config.SameDataDirPath(sess.DataDir(), vault1) {
			t.Fatalf("expected vault1 active on Step 2, got %q", sess.DataDir())
		}

		// Go Back to Step 1 and pick vault2 -> hot-swaps live while staying in Onboarding!
		if err := tt.Click("Back"); err != nil {
			t.Fatalf("click Back: %v", err)
		}
		tt.Frame()
		if err := tt.Click("Change…"); err != nil {
			t.Fatalf("pick vault2 after Back: %v", err)
		}
		tt.Frame()
		tt.Frame()

		if sess.app.OnboardingStep() != 1 {
			t.Fatalf("expected to stay on Step 1 after live re-switch, got step %d", sess.app.OnboardingStep())
		}
		if !config.SameDataDirPath(sess.DataDir(), vault2) {
			t.Fatalf("expected live hot-swap to vault2, got %q", sess.DataDir())
		}
		if _, err := os.Stat(filepath.Join(vault1, "server.json")); !os.IsNotExist(err) {
			t.Fatalf("expected vault1/server.json removed after re-switch, stat err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(vault2, "server.json")); err != nil {
			t.Fatalf("expected vault2/server.json active after re-switch: %v", err)
		}
	})

	t.Run("ExternalMDSaveToMoteMaterializesDeferredWorkspaceOnDemand", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		mdPath := filepath.Join(t.TempDir(), "scratch.md")
		if err := os.WriteFile(mdPath, []byte("# Deferred External Note\n\nSaved directly.\n"), 0o644); err != nil {
			t.Fatalf("write md: %v", err)
		}

		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		defer sess.Close()

		if !sess.app.IsWorkspaceDeferred() {
			t.Fatal("expected clean session to start deferred")
		}
		ext := sess.app.NewExternalMDSession(mdPath, shell.ExternalMDHooks{})
		defer ext.Close()

		noteID, err := ext.SaveToMote(nil)
		if err != nil || noteID == "" {
			t.Fatalf("SaveToMote on deferred workspace failed: id=%q err=%v", noteID, err)
		}
		wantDir := filepath.Join(homeDir, ".mote")
		if !config.SameDataDirPath(sess.DataDir(), wantDir) {
			t.Fatalf("expected deferred workspace materialized at %q, got %q", wantDir, sess.DataDir())
		}
		found := false
		for _, n := range sess.appState.Snapshot().Notes {
			if n.ID == noteID && n.Title == "Deferred External Note" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected saved external note in snapshot, got %+v", sess.appState.Snapshot().Notes)
		}
	})
}
