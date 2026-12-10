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
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/shell"
	"github.com/Lynrando/Mote/internal/ui/state"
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
	t.Setenv("MOTE_SYNC_DIR", "")
	t.Setenv("MOTE_DEVICE_ID", "dev_desktop_test")
	t.Setenv("MOTE_SERVER", "")
	t.Setenv("MOTE_TOKEN", "")
	t.Setenv("MOTE_QUICKNOTE_HOTKEY", "")
	return homeDir, bootPath
}

func discardTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newSessionTester(sess *desktopSession) *ui.Tester {
	sess.waitInitialRefresh()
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

func assertNoSQLiteFilesInDir(t *testing.T, dir string) {
	t.Helper()
	for _, forbidden := range []string{"mote.db", "mote.db-wal", "mote.db-shm", "server.json"} {
		if _, err := os.Stat(filepath.Join(dir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("sync folder %s MUST NEVER contain %s (stat err=%v)", dir, forbidden, err)
		}
	}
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

func completeInlineSyncSetup(t *testing.T, tt *ui.Tester, passphrase string) {
	t.Helper()
	if !tt.HasText("Set sync passphrase") {
		t.Fatalf("expected inline 'Set sync passphrase' panel; texts=%v", tt.Texts())
	}
	if err := tt.Click("New passphrase (8+ characters)"); err != nil {
		if err2 := tt.Click("Passphrase (8+ chars)"); err2 != nil {
			t.Fatalf("focus passphrase field failed: %v / %v (texts=%v)", err, err2, tt.Texts())
		}
	}
	tt.Type(passphrase)
	tt.Frame()
	if err := tt.Click("Confirm passphrase"); err != nil {
		t.Fatalf("focus Confirm passphrase failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Type(passphrase)
	tt.Frame()
	if err := tt.Click("Enable encrypted sync"); err != nil {
		t.Fatalf("click Enable encrypted sync failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
}

func completeInlineSyncUnlock(t *testing.T, tt *ui.Tester, credential string) {
	t.Helper()
	if !tt.HasText("Unlock encrypted sync folder") {
		t.Fatalf("expected inline 'Unlock encrypted sync folder' panel; texts=%v", tt.Texts())
	}
	if err := tt.Click("Passphrase or recovery key"); err != nil {
		t.Fatalf("focus unlock field failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Type(credential)
	tt.Frame()
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("click Unlock failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
}

func TestDesktopSessionCleanFirstRunDeferredSyncFolderAndNoRepeatOnboarding(t *testing.T) {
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

	// 2. Pick Sync Folder A, then change mind to Sync Folder B — neither ~/.mote nor A/B are written yet.
	syncA := filepath.Join(t.TempDir(), "sync-a")
	syncB := filepath.Join(t.TempDir(), "sync-b")
	pickSeq := []string{syncA, syncB}
	pickIdx := 0
	sess1.app.SetOnboardingSyncDirPicker(func() (string, error) {
		dir := pickSeq[pickIdx]
		pickIdx++
		return dir, nil
	})

	if err := tt1.Click("Choose…"); err != nil {
		t.Fatalf("click Choose… (sync-a): %v", err)
	}
	tt1.Frame()
	completeInlineSyncSetup(t, tt1, "deferred-pass-a-2026")
	if err := tt1.Click("Change…"); err != nil {
		t.Fatalf("click Change… (sync-b): %v", err)
	}
	tt1.Frame()
	completeInlineSyncSetup(t, tt1, "deferred-pass-b-2026")

	if !tt1.HasText("sync-b") {
		t.Fatalf("expected Step 1 pill to show sync-b; texts=%v", tt1.Texts())
	}
	if tt1.HasText("takes effect on next launch") {
		t.Fatalf("live onboarding must NOT tell user to restart; texts=%v", tt1.Texts())
	}
	for _, untouched := range []string{defaultMoteDir, syncA, syncB} {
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

	// 4. Advance to Step 2 ("Next " + design.FormatShortcut("↵")) -> initializes SQLite in ~/.mote and wires sync-b for OpLog sync!
	if err := tt1.Click("Next " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("click Next ↵: %v", err)
	}
	tt1.Frame()
	tt1.Frame()

	if sess1.app.OnboardingStep() != 2 {
		t.Fatalf("expected Step 2 after Next ↵, got %d", sess1.app.OnboardingStep())
	}
	// Deferred first-run encrypted sync creation MUST surface the one-time Recovery Key card on Step 2!
	if !tt1.HasText("Save your recovery key") || !tt1.HasText("Copy") || !tt1.HasText("Save file…") || !tt1.HasText("I've saved it") {
		t.Fatalf("expected Recovery Key card on Step 2 after deferred encrypted sync initialization; texts=%v", tt1.Texts())
	}
	if err := tt1.Click("I've saved it"); err != nil {
		t.Fatalf("click I've saved it on Step 2: %v", err)
	}
	tt1.Frame()
	if sess1.app.SyncStatus().PendingRecoveryKey != "" {
		t.Fatalf("expected PendingRecoveryKey cleared after Step 2 ack, got %q", sess1.app.SyncStatus().PendingRecoveryKey)
	}
	if !config.SameDataDirPath(sess1.DataDir(), defaultMoteDir) {
		t.Fatalf("local SQLite DataDir = %q, want ~/.mote (%q)", sess1.DataDir(), defaultMoteDir)
	}
	if _, err := os.Stat(filepath.Join(defaultMoteDir, "mote.db")); err != nil {
		t.Fatalf("expected ~/.mote/mote.db initialized live: %v", err)
	}
	if _, err := os.Stat(filepath.Join(defaultMoteDir, "server.json")); err != nil {
		t.Fatalf("expected ~/.mote/server.json written live: %v", err)
	}
	if _, err := os.Stat(filepath.Join(defaultMoteDir, "desktop.json")); err != nil {
		t.Fatalf("expected ~/.mote/desktop.json written with staged hotkey: %v", err)
	}
	syncCfg := config.LoadSyncConfig(defaultMoteDir)
	if !syncCfg.Enabled || !config.SameDataDirPath(syncCfg.SyncDir, syncB) {
		t.Fatalf("expected ~/.mote/sync.json enabled for sync-b, got %+v", syncCfg)
	}
	if _, err := os.Stat(filepath.Join(syncB, "manifest.json")); err != nil {
		t.Fatalf("expected sync-b/manifest.json created: %v", err)
	}
	assertNoSQLiteFilesInDir(t, syncB)
	if _, err := os.Stat(syncA); !os.IsNotExist(err) {
		t.Fatalf("expected abandoned sync-a STILL absent, stat err=%v", err)
	}

	// 5. On Step 2, import a Markdown folder AND finish with Sample workspace ON -> writes to ~/.mote and syncs to sync-b!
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

	if err := tt1.Click("Get started " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("click Get started ↵: %v", err)
	}
	tt1.Frame()
	tt1.Frame()

	if sess1.app.OnboardingStep() != 0 {
		t.Fatalf("expected Onboarding finished immediately without restart, got step %d", sess1.app.OnboardingStep())
	}
	diskPrefs := state.LoadUIPrefs(defaultMoteDir)
	if !diskPrefs.OnboardingCompleted || !diskPrefs.DemoSeeded {
		t.Fatalf("expected ~/.mote/ui_prefs.json OnboardingCompleted=true & DemoSeeded=true, got %+v", diskPrefs)
	}
	if !tt1.HasText("Welcome to Mote") || !tt1.HasText("Imported Vault Note") {
		t.Fatalf("expected live workspace in ~/.mote to show both Welcome to Mote and Imported Vault Note; texts=%v", tt1.Texts())
	}

	// 6. Quit -> flushes OpLog chunks into sync-b/ops/<device_id>/ and cleans up server.json.
	sess1.Close()
	assertNoSQLiteFilesInDir(t, syncB)
	if _, err := os.Stat(filepath.Join(defaultMoteDir, "server.json")); !os.IsNotExist(err) {
		t.Fatalf("expected ~/.mote/server.json cleaned up on shutdown, stat err=%v", err)
	}
	opEntries, err := os.ReadDir(filepath.Join(syncB, "ops", "dev_desktop_test"))
	if err != nil || len(opEntries) == 0 {
		t.Fatalf("expected immutable OpLog chunks flushed into sync-b/ops/dev_desktop_test, entries=%v err=%v", opEntries, err)
	}

	// 7. Relaunch Mote -> opens ~/.mote directly with sync-b still active, NEVER re-entering Onboarding!
	sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession #2 (relaunch): %v", err)
	}
	defer sess2.Close()

	tt2 := newSessionTester(sess2)
	if sess2.app.OnboardingStep() != 0 {
		t.Fatalf("second launch MUST NOT re-enter Onboarding, got step %d", sess2.app.OnboardingStep())
	}
	if !config.SameDataDirPath(sess2.DataDir(), defaultMoteDir) {
		t.Fatalf("second launch DataDir = %q, want %q", sess2.DataDir(), defaultMoteDir)
	}
	if st := sess2.app.SyncStatus(); !st.Enabled || !config.SameDataDirPath(st.SyncDir, syncB) {
		t.Fatalf("second launch SyncStatus = %+v, want enabled on %q", st, syncB)
	}
	if got := sess2.settings.Get().QuickNoteHotkey; got != "Alt+Shift+Q" {
		t.Fatalf("second launch QuickNoteHotkey = %q, want Alt+Shift+Q", got)
	}
	if !tt2.HasText("Welcome to Mote") || !tt2.HasText("Imported Vault Note") {
		t.Fatalf("second launch missing persisted notes from ~/.mote; texts=%v", tt2.Texts())
	}
}

func TestDesktopSessionQuitOnStep1AndSkipSyncFolder(t *testing.T) {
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

	// Subtest B: Choosing Sync Folder and clicking Skip opens empty workspace in ~/.mote and stays empty on relaunch.
	t.Run("SkipSyncFolderDoesNotReenterOnboardingOrSeedDemo", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		defaultMoteDir := filepath.Join(homeDir, ".mote")
		emptySync := filepath.Join(t.TempDir(), "empty-sync-folder")

		sess1, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession #1: %v", err)
		}
		sess1.app.SetOnboardingSyncDirPicker(func() (string, error) {
			return emptySync, nil
		})
		tt1 := newSessionTester(sess1)
		if err := tt1.Click("Choose…"); err != nil {
			t.Fatalf("click Choose…: %v", err)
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
			t.Fatalf("expected Skip to leave empty local DB clean (0 notes), got %d", len(sess1.appState.Snapshot().Notes))
		}
		if !config.SameDataDirPath(sess1.DataDir(), defaultMoteDir) {
			t.Fatalf("expected local DB in ~/.mote, got %q", sess1.DataDir())
		}
		assertNoSQLiteFilesInDir(t, emptySync)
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

func TestDesktopSessionMultiDeviceSyncHydrationAndExistingLocal(t *testing.T) {
	// Subtest A: Mac A pushes notes to a shared Sync Folder -> fresh Mac B picks that Sync Folder on
	// Onboarding Step 1 -> local SQLite stays in Mac B's ~/.mote, hydrates Mac A's notes, and skips demo seeding.
	t.Run("OnboardingHydratesExistingSyncFolderFromAnotherDevice", func(t *testing.T) {
		sharedCloudDir := filepath.Join(t.TempDir(), "GoogleDrive-MoteSync")

		// Device A (CLI direct offline mode simulating another Mac) writes a note & syncs encrypted to sharedCloudDir.
		macADataDir := filepath.Join(t.TempDir(), "mac-a-dotmote")
		sharedPass := "multi-device-e2ee-pass-2026"
		t.Setenv("MOTE_DEVICE_ID", "dev_mac_alpha")
		runCLITest(t, "--direct", "--data", macADataDir, "add", "--title", "Synced From Mac A", "--tag", "cloud", "Written on Mac A.")
		runCLITest(t, "--direct", "--data", macADataDir, "sync", "set", sharedCloudDir, "--passphrase", sharedPass)
		assertNoSQLiteFilesInDir(t, sharedCloudDir)

		// Device B (clean fresh desktop install) picks sharedCloudDir on Onboarding Step 1 and unlocks with passphrase.
		homeB, _ := isolateDesktopTestEnv(t)
		t.Setenv("MOTE_DEVICE_ID", "dev_mac_beta")
		macBLocalDir := filepath.Join(homeB, ".mote")

		sessB, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession Mac B: %v", err)
		}
		defer sessB.Close()

		sessB.app.SetOnboardingSyncDirPicker(func() (string, error) {
			return sharedCloudDir, nil
		})
		ttB := newSessionTester(sessB)
		if err := ttB.Click("Choose…"); err != nil {
			t.Fatalf("click Choose…: %v", err)
		}
		ttB.Frame()
		completeInlineSyncUnlock(t, ttB, sharedPass)
		if !ttB.HasText("Encrypted sync folder unlocked — ready to sync.") {
			t.Fatalf("expected unlocked encrypted sync folder indicator on Step 1; texts=%v", ttB.Texts())
		}

		if err := ttB.Click("Next " + design.FormatShortcut("↵")); err != nil {
			t.Fatalf("click Next ↵: %v", err)
		}
		ttB.Frame()
		ttB.Frame()

		// Local SQLite is in Mac B's ~/.mote (ZERO SQLite in sharedCloudDir), and Mac A's note is already hydrated!
		if !config.SameDataDirPath(sessB.DataDir(), macBLocalDir) {
			t.Fatalf("Mac B local DataDir = %q, want %q", sessB.DataDir(), macBLocalDir)
		}
		assertNoSQLiteFilesInDir(t, sharedCloudDir)
		if ttB.HasText("Sample workspace") {
			t.Fatalf("hydrated existing sync folder must NOT offer Sample workspace seeding; texts=%v", ttB.Texts())
		}

		if err := ttB.Click("Get started " + design.FormatShortcut("↵")); err != nil {
			t.Fatalf("click Get started ↵: %v", err)
		}
		ttB.Frame()
		ttB.Frame()

		notes := sessB.appState.Snapshot().Notes
		if len(notes) != 1 || notes[0].Title != "Synced From Mac A" {
			t.Fatalf("expected Mac B to show only Synced From Mac A without demo clutter, got %+v", notes)
		}
		if !ttB.HasText("Synced From Mac A") {
			t.Fatalf("expected Synced From Mac A rendered on Mac B; texts=%v", ttB.Texts())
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

func TestDesktopSessionSettingsSyncFolderLiveSwitchErrorAndCLISync(t *testing.T) {
	homeDir, _ := isolateDesktopTestEnv(t)
	defaultMoteDir := filepath.Join(homeDir, ".mote")
	isolatedOther := filepath.Join(t.TempDir(), "isolated-other")
	syncDir1 := filepath.Join(t.TempDir(), "cloud-sync-one")
	syncDir2 := filepath.Join(t.TempDir(), "cloud-sync-two")

	// Start with ~/.mote already onboarded.
	if err := state.SaveUIPrefs(defaultMoteDir, state.UIPrefs{
		OnboardingCompleted: true,
		DemoSeeded:          true,
	}); err != nil {
		t.Fatalf("SaveUIPrefs(~/.mote): %v", err)
	}

	sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession: %v", err)
	}
	defer sess.Close()
	sess.Start()

	if _, err := sess.appState.NoteOps().CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:   "Local Note One",
		Content: "Initial note stored in ~/.mote.",
	}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = sess.appState.Refresh(context.Background())

	tt := newSessionTester(sess)
	if !tt.HasText("Local Note One") {
		t.Fatalf("expected Local Note One rendered; texts=%v", tt.Texts())
	}

	// 1. CLI default invocation discovers ~/.mote/server.json -> LIVE UI sync!
	runCLITest(t, "add", "--title", "CLI Live Default", "Created via local server discovery")
	waitForNoteInSnapshot(t, sess.appState, "CLI Live Default", 3*time.Second)
	tt.Frame()
	if !tt.HasText("CLI Live Default") {
		t.Fatalf("expected CLI Live Default synced live into MainView; texts=%v", tt.Texts())
	}

	// 2. CLI with explicit --data <other-dir> stays strictly isolated.
	runCLITest(t, "--data", isolatedOther, "add", "--title", "Other Vault Isolated", "Must stay isolated")
	time.Sleep(80 * time.Millisecond)
	for _, n := range sess.appState.Snapshot().Notes {
		if n.Title == "Other Vault Isolated" {
			t.Fatal("CLI write to isolatedOther leaked into ~/.mote")
		}
	}

	// 3. Settings error rollback: picking a regular file fails gracefully and stays Local only.
	badPath := filepath.Join(t.TempDir(), "not-a-folder.txt")
	if err := os.WriteFile(badPath, []byte("file"), 0o644); err != nil {
		t.Fatalf("write badPath: %v", err)
	}
	sess.app.OpenSettingsSection("sync_data")
	tt.Frame()
	tt.Frame()

	sess.app.SetSettingsSyncDirPicker(func() (string, error) {
		return badPath, nil
	})
	if err := tt.Click("Choose…"); err != nil {
		t.Fatalf("click Settings Choose… (badPath): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Failed to update sync folder") {
		t.Fatalf("expected ToastError 'Failed to update sync folder'; texts=%v", tt.Texts())
	}
	if sess.app.SyncStatus().Enabled {
		t.Fatalf("failed sync dir selection must keep sync disabled, got %+v", sess.app.SyncStatus())
	}

	// 4. Settings live connect to syncDir1: pushes existing ~/.mote notes encrypted immediately with ZERO SQLite in syncDir1!
	sess.app.SetSettingsSyncDirPicker(func() (string, error) {
		return syncDir1, nil
	})
	if err := tt.Click("Choose…"); err != nil {
		t.Fatalf("click Settings Choose… (syncDir1): %v", err)
	}
	tt.Frame()
	completeInlineSyncSetup(t, tt, "settings-live-sync1-2026")

	if !config.SameDataDirPath(sess.DataDir(), defaultMoteDir) {
		t.Fatalf("connecting sync folder must NOT move local SQLite away from ~/.mote, got %q", sess.DataDir())
	}
	if st := sess.app.SyncStatus(); !st.Enabled || !st.Encrypted || st.Locked || !config.SameDataDirPath(st.SyncDir, syncDir1) {
		t.Fatalf("expected live encrypted sync connected to syncDir1, got %+v", st)
	}
	if _, err := os.Stat(filepath.Join(syncDir1, "manifest.json")); err != nil {
		t.Fatalf("expected syncDir1/manifest.json created: %v", err)
	}
	assertNoSQLiteFilesInDir(t, syncDir1)
	if !tt.HasText("Encrypted") || !tt.HasText("Change…") {
		t.Fatalf("expected calm connected sync controls (Encrypted + Change…) in Settings; texts=%v", tt.Texts())
	}
	if tt.HasText("Sync now") || tt.HasText("Local storage") {
		t.Fatalf("Settings Sync folder must not expose Sync now or Local storage; texts=%v", tt.Texts())
	}

	// 5. Switch Sync Folder live to syncDir2 -> pushes encrypted baseline to syncDir2 without restarting!
	sess.app.SetSettingsSyncDirPicker(func() (string, error) {
		return syncDir2, nil
	})
	if err := tt.Click("Change…"); err != nil {
		t.Fatalf("click Settings Change… (syncDir2): %v", err)
	}
	tt.Frame()
	completeInlineSyncSetup(t, tt, "settings-live-sync2-2026")

	if st := sess.app.SyncStatus(); !st.Enabled || !config.SameDataDirPath(st.SyncDir, syncDir2) {
		t.Fatalf("expected live sync switched to syncDir2, got %+v", st)
	}
	if _, err := os.Stat(filepath.Join(syncDir2, "manifest.json")); err != nil {
		t.Fatalf("expected syncDir2/manifest.json created: %v", err)
	}
	assertNoSQLiteFilesInDir(t, syncDir2)

	// 6. Disconnect via ⋯ Sync options menu -> returns cleanly without deleting any notes!
	if err := tt.Click("Sync options"); err != nil {
		t.Fatalf("click Settings Sync options (⋯): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Disconnect…"); err != nil {
		t.Fatalf("click Settings Disconnect…: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Disconnect sync"); err != nil {
		t.Fatalf("confirm Disconnect sync: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if sess.app.SyncStatus().Enabled {
		t.Fatalf("expected sync disabled after Disconnect, got %+v", sess.app.SyncStatus())
	}
	if !tt.HasText("Choose…") || tt.HasText("Local only") {
		t.Fatalf("expected clean Choose… without Local only pill after Disconnect; texts=%v", tt.Texts())
	}
	if len(sess.appState.Snapshot().Notes) < 2 {
		t.Fatalf("Disconnect must keep all local notes intact, got %d", len(sess.appState.Snapshot().Notes))
	}

	// 7. Relaunch -> remains local-only with all notes intact and NO Onboarding!
	sess.Close()
	sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession relaunch: %v", err)
	}
	defer sess2.Close()

	tt2 := newSessionTester(sess2)
	if sess2.app.OnboardingStep() != 0 {
		t.Fatalf("relaunch must NOT enter Onboarding, got step %d", sess2.app.OnboardingStep())
	}
	if sess2.app.SyncStatus().Enabled {
		t.Fatalf("relaunch after Disconnect should remain local-only, got %+v", sess2.app.SyncStatus())
	}
	if !tt2.HasText("Local Note One") || !tt2.HasText("CLI Live Default") {
		t.Fatalf("relaunch missing persisted notes; texts=%v", tt2.Texts())
	}
}

func TestDesktopSessionOnboardingBackReswitchAndDeferredExternalMDSave(t *testing.T) {
	t.Run("BackFromStep2ReswitchesSyncFolderLive", func(t *testing.T) {
		homeDir, _ := isolateDesktopTestEnv(t)
		defaultMoteDir := filepath.Join(homeDir, ".mote")
		sync1 := filepath.Join(t.TempDir(), "step1-sync-one")
		sync2 := filepath.Join(t.TempDir(), "step1-sync-two")

		sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
		if err != nil {
			t.Fatalf("openDesktopSession: %v", err)
		}
		defer sess.Close()

		picks := []string{sync1, sync2}
		idx := 0
		sess.app.SetOnboardingSyncDirPicker(func() (string, error) {
			d := picks[idx]
			idx++
			return d, nil
		})

		tt := newSessionTester(sess)
		if err := tt.Click("Choose…"); err != nil {
			t.Fatalf("pick sync1: %v", err)
		}
		tt.Frame()
		completeInlineSyncSetup(t, tt, "step1-sync1-pass-2026")
		if err := tt.Click("Next " + design.FormatShortcut("↵")); err != nil {
			t.Fatalf("advance to Step 2: %v", err)
		}
		tt.Frame()
		if !config.SameDataDirPath(sess.DataDir(), defaultMoteDir) {
			t.Fatalf("expected ~/.mote active on Step 2, got %q", sess.DataDir())
		}
		if st := sess.app.SyncStatus(); !st.Enabled || !config.SameDataDirPath(st.SyncDir, sync1) {
			t.Fatalf("expected sync1 active on Step 2, got %+v", st)
		}

		// Go Back to Step 1 and pick sync2 -> switches Sync Folder live while keeping ~/.mote and staying in Onboarding!
		if err := tt.Click("Back"); err != nil {
			t.Fatalf("click Back: %v", err)
		}
		tt.Frame()
		if err := tt.Click("Change…"); err != nil {
			t.Fatalf("pick sync2 after Back: %v", err)
		}
		tt.Frame()
		completeInlineSyncSetup(t, tt, "step1-sync2-pass-2026")

		if sess.app.OnboardingStep() != 1 {
			t.Fatalf("expected to stay on Step 1 after live sync re-switch, got step %d", sess.app.OnboardingStep())
		}
		if !config.SameDataDirPath(sess.DataDir(), defaultMoteDir) {
			t.Fatalf("local SQLite must remain in ~/.mote, got %q", sess.DataDir())
		}
		if st := sess.app.SyncStatus(); !st.Enabled || !config.SameDataDirPath(st.SyncDir, sync2) {
			t.Fatalf("expected live sync switched to sync2, got %+v", st)
		}
		assertNoSQLiteFilesInDir(t, sync1)
		assertNoSQLiteFilesInDir(t, sync2)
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

func TestDesktopSessionLegacyBootstrapMigrationToDefaultDotMote(t *testing.T) {
	homeDir, _ := isolateDesktopTestEnv(t)
	defaultMoteDir := filepath.Join(homeDir, ".mote")
	legacyDir := filepath.Join(t.TempDir(), "LegacyCloudVault")

	// Seed a legacy install whose SQLite + encrypted sync keys lived in a custom bootstrap.json directory.
	legacySyncDir := filepath.Join(t.TempDir(), "LegacyEncryptedSync")
	runCLITest(t, "--direct", "--data", legacyDir, "add", "--title", "Legacy Cloud Note", "Preserve me during migration.")
	runCLITest(t, "--direct", "--data", legacyDir, "sync", "set", legacySyncDir, "--passphrase", "legacy-migrate-pass-2026")
	if _, err := config.SaveBootstrapDataDir(legacyDir); err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}
	if err := state.SaveUIPrefs(legacyDir, state.UIPrefs{
		OnboardingCompleted: true,
		DemoSeeded:          true,
	}); err != nil {
		t.Fatalf("SaveUIPrefs: %v", err)
	}

	sess, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession legacy: %v", err)
	}
	defer sess.Close()

	if !config.SameDataDirPath(sess.DataDir(), legacyDir) {
		t.Fatalf("expected legacyDir active initially, got %q", sess.DataDir())
	}

	sess.app.OpenSettings()
	tt := newSessionTester(sess)
	if tt.HasText("Local storage") || tt.HasText("Move to ~/.mote") {
		t.Fatalf("Settings UI must keep ~/.mote internal and hidden; texts=%v", tt.Texts())
	}

	if _, err := sess.app.MigrateLocalStorageToDefault(); err != nil {
		t.Fatalf("MigrateLocalStorageToDefault: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st := sess.app.SyncStatus(); !st.Enabled || st.Locked {
		t.Fatalf("expected migrated ~/.mote workspace to preserve unlocked E2EE keys/, got %+v", st)
	}
	tt.Frame()
	tt.Frame()

	// Active SQLite is now ~/.mote, bootstrap.json is cleared, note is preserved, and legacyDir stays untouched as backup!
	if !config.SameDataDirPath(sess.DataDir(), defaultMoteDir) {
		t.Fatalf("expected active DataDir migrated to ~/.mote (%q), got %q", defaultMoteDir, sess.DataDir())
	}
	if got := config.LoadBootstrapDataDir(); got != "" {
		t.Fatalf("expected bootstrap.json cleared after migration, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "mote.db")); err != nil {
		t.Fatalf("expected legacyDir/mote.db preserved untouched as backup: %v", err)
	}
	found := false
	for _, n := range sess.appState.Snapshot().Notes {
		if n.Title == "Legacy Cloud Note" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Legacy Cloud Note preserved in ~/.mote after migration; notes=%+v", sess.appState.Snapshot().Notes)
	}

	// Relaunch opens ~/.mote directly with the migrated note and no onboarding.
	sess.Close()
	sess2, err := openDesktopSession([]string{"--addr", "127.0.0.1:0"}, discardTestLogger())
	if err != nil {
		t.Fatalf("openDesktopSession relaunch: %v", err)
	}
	defer sess2.Close()
	if !config.SameDataDirPath(sess2.DataDir(), defaultMoteDir) {
		t.Fatalf("relaunch DataDir = %q, want %q", sess2.DataDir(), defaultMoteDir)
	}
	tt2 := newSessionTester(sess2)
	if !tt2.HasText("Legacy Cloud Note") {
		t.Fatalf("relaunch missing migrated Legacy Cloud Note; texts=%v", tt2.Texts())
	}
}
