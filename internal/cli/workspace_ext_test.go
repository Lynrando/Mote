package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runDirectCLI(t *testing.T, dataDir string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	r := &Runner{
		In:         bytes.NewReader(nil),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: true,
	}
	fullArgs := append([]string{"--direct", "--data", dataDir}, args...)
	err := r.Run(context.Background(), fullArgs)
	return out.String(), err
}

func TestCLIInboxSkillsLintMemoryAndParityDirect(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Skills: ls -> create -> sync -> disable -> rm
	skOut, err := runDirectCLI(t, dataDir, "skill", "ls", "--json")
	if err != nil {
		t.Fatalf("skill ls: %v", err)
	}
	if !strings.Contains(skOut, "mote-inbox-organizer") || !strings.Contains(skOut, "mote-workspace-lint") || !strings.Contains(skOut, "mote-agent-memory") {
		t.Fatalf("expected all 4 built-in skills in skill ls output: %s", skOut)
	}
	if _, err := runDirectCLI(t, dataDir, "skill", "create", "cli-test-skill", "--desc", "CLI created skill", "--content", "# CLI Skill\n"); err != nil {
		t.Fatalf("skill create: %v", err)
	}
	syncRoot := t.TempDir()
	syncOut, err := runDirectCLI(t, dataDir, "skill", "sync", "--skill", "cli-test-skill", "--dir", syncRoot, "--json")
	if err != nil {
		t.Fatalf("skill sync: %v", err)
	}
	if !strings.Contains(syncOut, "installed") {
		t.Fatalf("expected installed in skill sync output: %s", syncOut)
	}
	if _, err := os.Stat(filepath.Join(syncRoot, "cli-test-skill", "SKILL.md")); err != nil {
		t.Fatalf("missing synced SKILL.md: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "skill", "disable", "cli-test-skill"); err != nil {
		t.Fatalf("skill disable: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "skill", "rm", "cli-test-skill"); err != nil {
		t.Fatalf("skill rm: %v", err)
	}

	// 2. Inbox: add -> ls -> policy -> snooze -> sweep
	capOut, err := runDirectCLI(t, dataDir, "inbox", "add", "Investigate Electron frame timing #perf", "--json")
	if err != nil {
		t.Fatalf("inbox add: %v", err)
	}
	var capNote struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(capOut), &capNote); err != nil || capNote.ID == "" {
		t.Fatalf("expected captured note id: %s", capOut)
	}
	listOut, err := runDirectCLI(t, dataDir, "inbox", "ls", "--state", "active", "--json")
	if err != nil || !strings.Contains(listOut, capNote.ID) {
		t.Fatalf("inbox ls failed (%v): %s", err, listOut)
	}
	polOut, err := runDirectCLI(t, dataDir, "inbox", "policy", "set", "--stale-days", "5", "--delete-days", "14", "--json")
	if err != nil || !strings.Contains(polOut, `"stale_after_days": 5`) {
		t.Fatalf("inbox policy set failed (%v): %s", err, polOut)
	}
	// Turning off auto-transitions must be rejected.
	if _, err := runDirectCLI(t, dataDir, "inbox", "policy", "set", "--stale-days", "0"); err == nil {
		t.Fatalf("expected error when setting --stale-days 0")
	}
	if _, err := runDirectCLI(t, dataDir, "inbox", "policy", "set", "--delete-days", "0"); err == nil {
		t.Fatalf("expected error when setting --delete-days 0")
	}
	if _, err := runDirectCLI(t, dataDir, "inbox", "policy", "set", "--enabled=false"); err == nil {
		t.Fatalf("expected error when setting --enabled=false")
	}
	if _, err := runDirectCLI(t, dataDir, "inbox", "snooze", capNote.ID, "--days", "7"); err != nil {
		t.Fatalf("inbox snooze: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "inbox", "sweep", "--dry-run", "--json"); err != nil {
		t.Fatalf("inbox sweep: %v", err)
	}

	// 3. Memory: add -> recall -> verify -> export to temp file
	memOut, err := runDirectCLI(t, dataDir, "memory", "add", "Always keep zero node_modules in Electron asar", "--kind", "rule", "--scope", "project", "--project", "Mote", "--agent", "claude", "--pin", "--json")
	if err != nil {
		t.Fatalf("memory add: %v", err)
	}
	var memObj struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(memOut), &memObj); err != nil || memObj.ID == "" {
		t.Fatalf("expected memory id: %s", memOut)
	}
	recOut, err := runDirectCLI(t, dataDir, "memory", "recall", "node_modules Electron", "--project", "Mote", "--json")
	if err != nil || !strings.Contains(recOut, memObj.ID) {
		t.Fatalf("memory recall failed (%v): %s", err, recOut)
	}
	if _, err := runDirectCLI(t, dataDir, "memory", "verify", memObj.ID); err != nil {
		t.Fatalf("memory verify: %v", err)
	}
	expFile := filepath.Join(t.TempDir(), "CLAUDE.md")
	if _, err := runDirectCLI(t, dataDir, "memory", "export", "--file", expFile, "--pinned"); err != nil {
		t.Fatalf("memory export: %v", err)
	}
	rawExp, _ := os.ReadFile(expFile)
	if !strings.Contains(string(rawExp), "<!-- mote:memory:start -->") {
		t.Fatalf("expected fenced memory block in %s", string(rawExp))
	}

	// 4. Lint + Graph + Tags + Trash + History Snapshot + Config + Vault + Status
	if _, err := runDirectCLI(t, dataDir, "lint", "--scope", "all", "--json"); err != nil {
		t.Fatalf("lint: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "graph", "--json"); err != nil {
		t.Fatalf("graph: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "tags", "ls", "--json"); err != nil {
		t.Fatalf("tags ls: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "tags", "rename", "perf", "performance"); err != nil {
		t.Fatalf("tags rename: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "history", "snapshot", capNote.ID, "--json"); err != nil {
		t.Fatalf("history snapshot: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "trash", "ls", "--json"); err != nil {
		t.Fatalf("trash ls: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "config", "set", "home_view_mode", "list"); err != nil {
		t.Fatalf("config set: %v", err)
	}
	if _, err := runDirectCLI(t, dataDir, "vault", "ls", "--json"); err != nil {
		t.Fatalf("vault ls: %v", err)
	}
	stOut, err := runDirectCLI(t, dataDir, "status", "--json")
	if err != nil || !strings.Contains(stOut, `"inbox_active": 1`) {
		t.Fatalf("status failed (%v): %s", err, stOut)
	}
}
