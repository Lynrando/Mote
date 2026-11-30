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
	dirA := filepath.Join(t.TempDir(), "dev-a-local")
	dirB := filepath.Join(t.TempDir(), "dev-b-local")
	syncDir := filepath.Join(t.TempDir(), "shared-cloud-sync")

	// 1. Device A creates a note before configuring sync, then runs `mote sync set <syncDir>`.
	t.Setenv(config.EnvDeviceID, "cli_dev_a")
	rawNote1 := runDirectCLIJSON(t, dirA, "add", "--title", "First Note", "--tag", "sync", "Initial body from A.")
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(rawNote1), &note1); err != nil {
		t.Fatalf("decode note1: %v", err)
	}

	rawSetA := runDirectCLIJSON(t, dirA, "sync", "set", syncDir)
	var setResA SyncActionResult
	if err := json.Unmarshal([]byte(rawSetA), &setResA); err != nil {
		t.Fatalf("decode sync set A: %v", err)
	}
	if !setResA.Status.Enabled || !config.SameDataDirPath(setResA.Status.SyncDir, syncDir) {
		t.Fatalf("unexpected sync status A: %+v", setResA.Status)
	}
	if setResA.Report == nil || setResA.Report.PushedOps == 0 {
		t.Fatalf("expected baseline pushed ops on Device A, got %+v", setResA.Report)
	}
	for _, forbidden := range []string{"mote.db", "mote.db-wal", "mote.db-shm"} {
		if _, err := os.Stat(filepath.Join(syncDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("sync folder MUST NEVER contain %s", forbidden)
		}
	}

	// 2. Device A adds a second note offline WITHOUT calling `mote sync` — direct cleanup must auto-flush outbox!
	_ = runDirectCLIJSON(t, dirA, "add", "--title", "Auto Flushed Offline Note", "Flushed on CLI exit.")

	// 3. Device B connects to the same Sync Folder -> receives BOTH notes immediately!
	t.Setenv(config.EnvDeviceID, "cli_dev_b")
	rawSetB := runDirectCLIJSON(t, dirB, "sync", "set", syncDir)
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

	// 4. Device B appends to note1 (auto-flushes on exit) -> Device A runs `mote sync` -> sees B's edit!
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

	// 5. Device B disables sync (`mote sync off`), verifies `sync status --json` and error on `mote sync`.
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
