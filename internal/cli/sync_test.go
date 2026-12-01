package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

func runDirectCLIJSON(t *testing.T, dataDir string, args ...string) string {
	t.Helper()
	var out, errBuf bytes.Buffer
	runner := &Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errBuf,
		StdinIsTTY: true,
	}
	full := append([]string{"--direct", "--data", dataDir, "--json"}, args...)
	if err := runner.Run(context.Background(), full); err != nil {
		t.Fatalf("cli %v failed: %v (stderr=%s)", full, err, errBuf.String())
	}
	return out.String()
}

func TestCLISyncTwoDevicesOfflineOutboxFlushAndRoundTrip(t *testing.T) {
	t.Setenv(config.EnvSyncDir, "")
	t.Setenv(config.EnvSyncPassphrase, "")
	dirA := filepath.Join(t.TempDir(), "dev-a-local")
	dirB := filepath.Join(t.TempDir(), "dev-b-local")
	syncDir := filepath.Join(t.TempDir(), "shared-cloud-sync")
	passphrase := "cli-e2ee-passphrase-2026"

	// 1. Device A creates a note before configuring sync, then runs `mote sync set <syncDir> --passphrase ...`.
	t.Setenv(config.EnvDeviceID, "cli_dev_a")
	rawNote1 := runDirectCLIJSON(t, dirA, "add", "--title", "First Note", "--tag", "sync", "Initial body from A.")
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(rawNote1), &note1); err != nil {
		t.Fatalf("decode note1: %v", err)
	}

	rawSetA := runDirectCLIJSON(t, dirA, "sync", "set", syncDir, "--passphrase", passphrase)
	var setResA SyncActionResult
	if err := json.Unmarshal([]byte(rawSetA), &setResA); err != nil {
		t.Fatalf("decode sync set A: %v", err)
	}
	if !setResA.Status.Enabled || !setResA.Status.Encrypted || setResA.Status.Locked || !config.SameDataDirPath(setResA.Status.SyncDir, syncDir) {
		t.Fatalf("unexpected sync status A: %+v", setResA.Status)
	}
	if !strings.HasPrefix(setResA.RecoveryKey, "MOTE-") {
		t.Fatalf("expected recovery key returned on initial encrypted setup, got %q", setResA.RecoveryKey)
	}
	if setResA.Report == nil || setResA.Report.PushedOps == 0 {
		t.Fatalf("expected baseline pushed ops on Device A, got %+v", setResA.Report)
	}
	for _, forbidden := range []string{"mote.db", "mote.db-wal", "mote.db-shm"} {
		if _, err := os.Stat(filepath.Join(syncDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("sync folder MUST NEVER contain %s", forbidden)
		}
	}

	// 2. Device A adds a second note offline WITHOUT passing any passphrase — cached local VEK auto-encrypts & flushes on CLI exit!
	_ = runDirectCLIJSON(t, dirA, "add", "--title", "Auto Flushed Offline Note", "Flushed on CLI exit.")

	// 3. Device B connects to the same encrypted Sync Folder with passphrase -> receives BOTH notes as local plaintext!
	t.Setenv(config.EnvDeviceID, "cli_dev_b")
	rawSetB := runDirectCLIJSON(t, dirB, "sync", "set", syncDir, "--passphrase", passphrase)
	var setResB SyncActionResult
	if err := json.Unmarshal([]byte(rawSetB), &setResB); err != nil {
		t.Fatalf("decode sync set B: %v", err)
	}
	if setResB.Report == nil || setResB.Report.PulledOps == 0 {
		t.Fatalf("expected Device B to pull ops from Device A, got %+v", setResB.Report)
	}

	rawListB := runDirectCLIJSON(t, dirB, "ls", "--limit", "20")
	var listB noteops.NoteListResult
	if err := json.Unmarshal([]byte(rawListB), &listB); err != nil {
		t.Fatalf("decode ls B: %v", err)
	}
	titlesB := make(map[string]bool)
	for _, item := range listB.Notes {
		titlesB[item.Title] = true
	}
	if !titlesB["First Note"] || !titlesB["Auto Flushed Offline Note"] {
		t.Fatalf("Device B missing synced notes from Device A: got %+v", titlesB)
	}

	// 4. Device B appends to note1 (auto-flushes encrypted on exit) -> Device A runs `mote sync` -> sees B's edit in plaintext!
	_ = runDirectCLIJSON(t, dirB, "append", note1.ID, "Appended from Device B.")

	t.Setenv(config.EnvDeviceID, "cli_dev_a")
	rawSyncA := runDirectCLIJSON(t, dirA, "sync")
	var syncResA SyncActionResult
	if err := json.Unmarshal([]byte(rawSyncA), &syncResA); err != nil {
		t.Fatalf("decode sync A: %v", err)
	}
	if syncResA.Report == nil || syncResA.Report.PulledOps == 0 {
		t.Fatalf("expected Device A to pull Device B's append, got %+v", syncResA.Report)
	}

	rawShowA := runDirectCLIJSON(t, dirA, "show", note1.ID)
	var shownA noteops.NoteDetail
	if err := json.Unmarshal([]byte(rawShowA), &shownA); err != nil {
		t.Fatalf("decode show A: %v", err)
	}
	if !strings.Contains(shownA.Markdown, "Appended from Device B.") {
		t.Fatalf("expected Device A note body to include Device B append, got %q", shownA.Markdown)
	}

	// 5. Device A locks sync (`mote sync lock`) -> local `mote show` still sees plaintext, then unlocks via recovery key and rotates passphrase!
	rawLockA := runDirectCLIJSON(t, dirA, "sync", "lock")
	var lockResA SyncActionResult
	if err := json.Unmarshal([]byte(rawLockA), &lockResA); err != nil {
		t.Fatalf("decode lock A: %v", err)
	}
	if !lockResA.Status.Locked || lockResA.Status.State != syncfolder.StateLocked {
		t.Fatalf("expected locked state on A, got %+v", lockResA.Status)
	}
	rawShowLocked := runDirectCLIJSON(t, dirA, "show", note1.ID)
	if !strings.Contains(rawShowLocked, "Appended from Device B.") {
		t.Fatalf("CLI show must still read local plaintext while sync is locked, got %q", rawShowLocked)
	}
	rawUnlockA := runDirectCLIJSON(t, dirA, "sync", "unlock", "--recovery-key", setResA.RecoveryKey)
	var unlockResA SyncActionResult
	if err := json.Unmarshal([]byte(rawUnlockA), &unlockResA); err != nil {
		t.Fatalf("decode unlock A: %v", err)
	}
	if unlockResA.Status.Locked {
		t.Fatalf("expected unlocked status on A, got %+v", unlockResA.Status)
	}
	rawPasswdA := runDirectCLIJSON(t, dirA, "sync", "passwd", "--passphrase", "cli-new-passphrase-2026", "--rotate-recovery")
	var passwdResA SyncActionResult
	if err := json.Unmarshal([]byte(rawPasswdA), &passwdResA); err != nil {
		t.Fatalf("decode passwd A: %v", err)
	}
	if passwdResA.RecoveryKey == "" || passwdResA.RecoveryKey == setResA.RecoveryKey {
		t.Fatalf("expected rotated recovery key from sync passwd, got %q", passwdResA.RecoveryKey)
	}

	// `mote sync passwd` without --passphrase MUST fail even if MOTE_SYNC_PASSPHRASE is set in env!
	t.Setenv(config.EnvSyncPassphrase, "old-env-secret-must-not-be-reused")
	{
		var o, e bytes.Buffer
		r := &Runner{In: strings.NewReader(""), Out: &o, ErrOut: &e, StdinIsTTY: true}
		if err := r.Run(context.Background(), []string{"--direct", "--data", dirA, "sync", "passwd"}); err == nil {
			t.Fatal("expected `mote sync passwd` without --passphrase to fail instead of reusing MOTE_SYNC_PASSPHRASE")
		}
		// Passing both --passphrase and --recovery-key must be rejected cleanly.
		if err := r.Run(context.Background(), []string{"--direct", "--data", dirA, "sync", "unlock", "--passphrase", "a", "--recovery-key", "b"}); err == nil {
			t.Fatal("expected error when both --passphrase and --recovery-key are provided")
		}
	}
	t.Setenv(config.EnvSyncPassphrase, "")

	// 6. Device B disables sync (`mote sync off`), verifies `sync status --json` and error on `mote sync`.
	t.Setenv(config.EnvDeviceID, "cli_dev_b")
	rawOffB := runDirectCLIJSON(t, dirB, "sync", "off")
	var offResB SyncActionResult
	if err := json.Unmarshal([]byte(rawOffB), &offResB); err != nil {
		t.Fatalf("decode sync off B: %v", err)
	}
	if offResB.Status.Enabled || offResB.Status.State != syncfolder.StateDisabled {
		t.Fatalf("expected sync disabled after off, got %+v", offResB.Status)
	}

	rawStatusB := runDirectCLIJSON(t, dirB, "sync", "status")
	var stB syncfolder.SyncStatus
	if err := json.Unmarshal([]byte(rawStatusB), &stB); err != nil {
		t.Fatalf("decode sync status B: %v", err)
	}
	if stB.Enabled {
		t.Fatalf("expected sync status Enabled=false after off, got %+v", stB)
	}

	var outErr, errBuf bytes.Buffer
	runner := &Runner{In: strings.NewReader(""), Out: &outErr, ErrOut: &errBuf, StdinIsTTY: true}
	if err := runner.Run(context.Background(), []string{"--direct", "--data", dirB, "sync"}); err == nil {
		t.Fatal("expected error running `mote sync` when sync folder is disabled")
	}
}
