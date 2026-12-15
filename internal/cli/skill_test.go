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

func runSkillCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	r := &Runner{
		In:         bytes.NewReader(nil),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: true,
	}
	err := r.Run(context.Background(), args)
	return out.String(), err
}

func TestSkillShowAndJSON(t *testing.T) {
	if !IsCLISubcommand("skill") {
		t.Fatal("IsCLISubcommand(\"skill\") = false, want true")
	}

	plain, err := runSkillCLI(t, "skill", "show")
	if err != nil {
		t.Fatalf("skill show: %v", err)
	}
	plainNorm := strings.ReplaceAll(plain, "\r\n", "\n")
	if !strings.HasPrefix(plainNorm, "---\nname: mote\n") {
		t.Fatalf("skill show output missing YAML frontmatter: %q", plain[:min(80, len(plain))])
	}

	rawJSON, err := runSkillCLI(t, "skill", "show", "--json")
	if err != nil {
		t.Fatalf("skill show --json: %v", err)
	}
	var payload struct {
		Name    string   `json:"name"`
		File    string   `json:"file"`
		Files   []string `json:"files"`
		SHA256  string   `json:"sha256"`
		Content string   `json:"content"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
		t.Fatalf("unmarshal skill show --json: %v", err)
	}
	if payload.Name != "mote" || payload.File != "SKILL.md" || len(payload.SHA256) != 64 {
		t.Fatalf("unexpected skill show JSON payload: %+v", payload)
	}
	if len(payload.Files) < 2 {
		t.Fatalf("expected SKILL.md and references/commands.md, got %v", payload.Files)
	}

	refOut, err := runSkillCLI(t, "skill", "show", "--file", "references/commands.md")
	if err != nil {
		t.Fatalf("skill show --file references/commands.md: %v", err)
	}
	if !strings.Contains(refOut, "mote collection") || !strings.Contains(refOut, "mote mcp") {
		t.Fatalf("references/commands.md content unexpected")
	}
}

func TestSkillInstallStatusUpdateUninstallCustomDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills", "mote")

	// 1. Before install -> not_installed
	stOut, err := runSkillCLI(t, "skill", "status", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill status (before): %v", err)
	}
	if !strings.Contains(stOut, `"not_installed"`) {
		t.Fatalf("expected not_installed, got %s", stOut)
	}

	// 2. Install -> installed
	instOut, err := runSkillCLI(t, "skill", "install", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill install: %v", err)
	}
	if !strings.Contains(instOut, `"installed"`) {
		t.Fatalf("expected installed, got %s", instOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "references", "commands.md")); err != nil {
		t.Fatalf("expected references/commands.md written: %v", err)
	}

	// 3. Re-install -> up_to_date
	reinstOut, err := runSkillCLI(t, "skill", "install", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill re-install: %v", err)
	}
	if !strings.Contains(reinstOut, `"up_to_date"`) {
		t.Fatalf("expected up_to_date, got %s", reinstOut)
	}

	// 4. Modify SKILL.md -> status reports outdated, re-install updates cleanly
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: mote\ndescription: old\n---\nold\n"), 0o644); err != nil {
		t.Fatalf("write outdated SKILL.md: %v", err)
	}
	outdatedOut, err := runSkillCLI(t, "skill", "status", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill status (outdated): %v", err)
	}
	if !strings.Contains(outdatedOut, `"outdated"`) {
		t.Fatalf("expected outdated, got %s", outdatedOut)
	}
	updOut, err := runSkillCLI(t, "skill", "install", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill install (upgrade): %v", err)
	}
	if !strings.Contains(updOut, `"updated"`) {
		t.Fatalf("expected updated, got %s", updOut)
	}

	// 5. Uninstall -> removed
	rmOut, err := runSkillCLI(t, "skill", "uninstall", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("skill uninstall: %v", err)
	}
	if !strings.Contains(rmOut, `"removed"`) {
		t.Fatalf("expected removed, got %s", rmOut)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected %s removed, stat err = %v", dir, err)
	}
}

func TestSkillSafetyRefusesNonMoteDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "important.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatalf("write important.txt: %v", err)
	}

	if _, err := runSkillCLI(t, "skill", "install", "--dir", dir); err == nil || !strings.Contains(err.Error(), "non-Mote") {
		t.Fatalf("expected safety error on non-Mote dir install, got %v", err)
	}
	if _, err := runSkillCLI(t, "skill", "uninstall", "--dir", dir); err == nil || !strings.Contains(err.Error(), "does not look like a Mote skill") {
		t.Fatalf("expected safety error on non-Mote dir uninstall, got %v", err)
	}
}

func TestSkillTargetResolutionHomeOverride(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	out, err := runSkillCLI(t, "skill", "install", "--target", "agents,claude", "--json")
	if err != nil {
		t.Fatalf("skill install --target agents,claude: %v", err)
	}
	var parsed struct {
		Results []struct {
			Target string `json:"target"`
			Dir    string `json:"dir"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal skill install JSON: %v\n%s", err, out)
	}
	dirs := map[string]string{}
	for _, r := range parsed.Results {
		dirs[r.Target] = r.Dir
	}
	if dirs["agents"] != filepath.Join(fakeHome, ".agents", "skills", "mote") ||
		dirs["claude"] != filepath.Join(fakeHome, ".claude", "skills", "mote") {
		t.Fatalf("unexpected target paths in output: %s", out)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, ".agents", "skills", "mote", "SKILL.md")); err != nil {
		t.Fatalf("missing installed agents SKILL.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, ".claude", "skills", "mote", "SKILL.md")); err != nil {
		t.Fatalf("missing installed claude SKILL.md: %v", err)
	}
}
