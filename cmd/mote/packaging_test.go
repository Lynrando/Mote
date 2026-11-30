package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVersionFlagsAndOutput(t *testing.T) {
	prevVersion, prevCommit := version, commit
	version = "v0.2.0-test"
	commit = "deadbee"
	t.Cleanup(func() {
		version = prevVersion
		commit = prevCommit
	})

	for _, arg := range []string{"version", "-v", "--version"} {
		t.Run(arg, func(t *testing.T) {
			launch := classifyLaunchArgs([]string{arg}, t.TempDir())
			if launch.Mode != launchModeVersion {
				t.Fatalf("classifyLaunchArgs(%q).Mode = %v, want launchModeVersion", arg, launch.Mode)
			}

			origStdout := os.Stdout
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("os.Pipe: %v", err)
			}
			os.Stdout = w

			runErr := run([]string{arg})
			_ = w.Close()
			os.Stdout = origStdout

			var buf bytes.Buffer
			_, _ = io.Copy(&buf, r)
			_ = r.Close()

			if runErr != nil {
				t.Fatalf("run(%q): %v", arg, runErr)
			}
			out := strings.TrimSpace(buf.String())
			if !strings.Contains(out, "mote v0.2.0-test") || !strings.Contains(out, "commit deadbee") {
				t.Errorf("version output = %q, want version v0.2.0-test and commit deadbee", out)
			}
			wantPlatform := runtime.GOOS + "/" + runtime.GOARCH
			if !strings.Contains(out, wantPlatform) {
				t.Errorf("version output = %q, want platform %q", out, wantPlatform)
			}
		})
	}
}

func TestPackagingAssetsAndWorkflowPresent(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))

	// 1. Official macOS .icns icon must exist with valid Apple icns magic header.
	icnsPath := filepath.Join(repoRoot, "build", "icons", "AppIcon.icns")
	icnsBytes, err := os.ReadFile(icnsPath)
	if err != nil {
		t.Fatalf("read %s: %v", icnsPath, err)
	}
	if len(icnsBytes) < 8 || string(icnsBytes[:4]) != "icns" {
		t.Fatalf("%s is not a valid Apple .icns file (header=%q)", icnsPath, string(icnsBytes[:min(4, len(icnsBytes))]))
	}

	// 2. macOS packaging script must exist, be executable on Unix, and declare required bundle metadata.
	scriptPath := filepath.Join(repoRoot, "scripts", "package_macos.sh")
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat %s: %v", scriptPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Errorf("%s mode = %o, want executable bit set", scriptPath, info.Mode().Perm())
	}
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	scriptText := string(scriptBytes)
	for _, needle := range []string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"io.github.lynrando.mote",
		"CFBundleDocumentTypes",
		"UTImportedTypeDeclarations",
		"net.daringfireball.markdown",
		"CFBundleShortVersionString",
		"AppIcon.icns",
		"plutil -lint",
		"hdiutil create",
	} {
		if !strings.Contains(scriptText, needle) {
			t.Errorf("%s missing expected packaging directive %q", scriptPath, needle)
		}
	}

	// 3. GitHub Actions release workflow must exist and wire up packaging + release publishing.
	workflowPath := filepath.Join(repoRoot, ".github", "workflows", "release.yml")
	workflowBytes, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", workflowPath, err)
	}
	workflowText := string(workflowBytes)
	for _, needle := range []string{
		`"v*"`,
		"workflow_dispatch:",
		"contents: write",
		"go-version-file: go.mod",
		"./scripts/package_macos.sh",
		"actions/upload-artifact@v4",
		"actions/download-artifact@v4",
		"softprops/action-gh-release@v2",
		"generate_release_notes: true",
		"SHA256SUMS.txt",
		"package-cli:",
		"-tags cli",
		"skills/mote/SKILL.md",
	} {
		if !strings.Contains(workflowText, needle) {
			t.Errorf("%s missing expected workflow directive %q", workflowPath, needle)
		}
	}

	// 4. Standalone CLI installer script and bundled Agent Skill must exist and be well-formed.
	cliInstallPath := filepath.Join(repoRoot, "scripts", "install_cli.sh")
	cliInfo, err := os.Stat(cliInstallPath)
	if err != nil {
		t.Fatalf("stat %s: %v", cliInstallPath, err)
	}
	if runtime.GOOS != "windows" && cliInfo.Mode().Perm()&0o111 == 0 {
		t.Errorf("%s mode = %o, want executable bit set", cliInstallPath, cliInfo.Mode().Perm())
	}
	cliInstallBytes, err := os.ReadFile(cliInstallPath)
	if err != nil {
		t.Fatalf("read %s: %v", cliInstallPath, err)
	}
	cliInstallText := string(cliInstallBytes)
	for _, needle := range []string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"-tags cli",
		"skill install",
		"SHA256SUMS.txt",
	} {
		if !strings.Contains(cliInstallText, needle) {
			t.Errorf("%s missing expected installer directive %q", cliInstallPath, needle)
		}
	}

	skillPath := filepath.Join(repoRoot, "skills", "mote", "SKILL.md")
	skillBytes, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	if !strings.Contains(string(skillBytes), "name: mote") {
		t.Errorf("%s missing 'name: mote' frontmatter", skillPath)
	}

	// 5. macOS desktop one-line installer script must exist, be executable, and verify checksums.
	macInstallPath := filepath.Join(repoRoot, "scripts", "install_macos.sh")
	macInfo, err := os.Stat(macInstallPath)
	if err != nil {
		t.Fatalf("stat %s: %v", macInstallPath, err)
	}
	if runtime.GOOS != "windows" && macInfo.Mode().Perm()&0o111 == 0 {
		t.Errorf("%s mode = %o, want executable bit set", macInstallPath, macInfo.Mode().Perm())
	}
	macInstallBytes, err := os.ReadFile(macInstallPath)
	if err != nil {
		t.Fatalf("read %s: %v", macInstallPath, err)
	}
	macInstallText := string(macInstallBytes)
	for _, needle := range []string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"SHA256SUMS.txt",
		"hdiutil attach",
		"ditto",
		"com.apple.quarantine",
		"Mote.app",
	} {
		if !strings.Contains(macInstallText, needle) {
			t.Errorf("%s missing expected installer directive %q", macInstallPath, needle)
		}
	}
}
