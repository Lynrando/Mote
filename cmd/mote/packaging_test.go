package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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

	// 2. macOS packaging script must exist, be executable on Unix, and declare required bundle metadata + URL scheme + notarization.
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
		"CFBundleURLTypes",
		"${BUNDLE_ID}.url",
		"CFBundleURLSchemes",
		"<string>mote</string>",
		"UTImportedTypeDeclarations",
		"net.daringfireball.markdown",
		"CFBundleShortVersionString",
		"AppIcon.icns",
		"plutil -lint",
		"hdiutil create",
		"--notarize",
		"--skip-notarize",
		"xcrun notarytool submit",
		"xcrun stapler staple",
		"APPLE_SIGNING_IDENTITY",
		"APPLE_ID",
		"APPLE_TEAM_ID",
		"APPLE_APP_SPECIFIC_PASSWORD",
	} {
		if !strings.Contains(scriptText, needle) {
			t.Errorf("%s missing expected packaging directive %q", scriptPath, needle)
		}
	}
	if strings.Contains(scriptText, "com.lynran.mote.url") {
		t.Errorf("%s still contains hardcoded com.lynran.mote.url instead of ${BUNDLE_ID}.url", scriptPath)
	}

	// 3. GitHub Actions CI workflow must exist and verify pure-Go desktop + CLI across Linux, macOS, and Windows.
	ciPath := filepath.Join(repoRoot, ".github", "workflows", "ci.yml")
	ciBytes, err := os.ReadFile(ciPath)
	if err != nil {
		t.Fatalf("read %s: %v", ciPath, err)
	}
	ciText := string(ciBytes)
	for _, needle := range []string{
		"push:",
		"main",
		"pull_request:",
		"ubuntu-latest",
		"macos-15",
		"windows-latest",
		"go-version-file: go.mod",
		"CGO_ENABLED=0 go vet ./...",
		"CGO_ENABLED=0 go build ./...",
		"CGO_ENABLED=0 go build -tags cli ./cmd/mote",
		"CGO_ENABLED=0 go test -count=1 ./...",
		"CGO_ENABLED=0 go test -count=1 -tags cli ./cmd/mote",
	} {
		if !strings.Contains(ciText, needle) {
			t.Errorf("%s missing expected CI workflow directive %q", ciPath, needle)
		}
	}

	// 4. GitHub Actions release workflow must exist and wire up packaging + notarization + .deb + manifests + release publishing.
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
		"./scripts/package_linux.sh",
		"./scripts/gen_dist_manifests.sh",
		"APPLE_ID",
		"APPLE_TEAM_ID",
		"APPLE_APP_SPECIFIC_PASSWORD",
		"actions/upload-artifact@v4",
		"actions/download-artifact@v4",
		"softprops/action-gh-release@v2",
		"generate_release_notes: true",
		"SHA256SUMS.txt",
		"appimagetool-x86_64.AppImage",
		"APPIMAGE_EXTRACT_AND_RUN=1",
		"--artifacts-file",
		"dist/Mote-*-${{ matrix.goos }}-${{ matrix.goarch }}.AppImage",
		"release-assets/*.deb",
		"release-assets/*.AppImage",
		"mote.rb",
		"Lynrando.Mote.installer.yaml",
		"package-cli:",
		"-tags cli",
		"skills/mote/SKILL.md",
	} {
		if !strings.Contains(workflowText, needle) {
			t.Errorf("%s missing expected workflow directive %q", workflowPath, needle)
		}
	}
	if strings.Contains(workflowText, "CLEAN_VER") {
		t.Errorf("%s should not duplicate CLEAN_VER normalization from scripts/package_linux.sh", workflowPath)
	}

	linuxScriptPath := filepath.Join(repoRoot, "scripts", "package_linux.sh")
	linuxScriptBytes, err := os.ReadFile(linuxScriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", linuxScriptPath, err)
	}
	linuxScriptText := string(linuxScriptBytes)
	for _, needle := range []string{
		"APPIMAGE_EXTRACT_AND_RUN=1",
		"--artifacts-file",
	} {
		if !strings.Contains(linuxScriptText, needle) {
			t.Errorf("%s missing expected packaging directive %q", linuxScriptPath, needle)
		}
	}

	// 5. Linux packaging and manifest generator scripts must exist and be executable on Unix.
	for _, relScript := range []string{
		filepath.Join("scripts", "package_linux.sh"),
		filepath.Join("scripts", "gen_dist_manifests.sh"),
	} {
		full := filepath.Join(repoRoot, relScript)
		st, err := os.Stat(full)
		if err != nil {
			t.Fatalf("stat %s: %v", full, err)
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
			t.Errorf("%s mode = %o, want executable bit set", full, st.Mode().Perm())
		}
	}

	// 6. Standalone CLI installer script and bundled Agent Skill must exist and be well-formed.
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

	// 7. macOS desktop one-line installer script must exist, be executable, and verify checksums.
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

func TestPackagingMacOSURLSchemeAndNotarization(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix bash packaging script execution skipped on Windows")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "scripts", "package_macos.sh")

	// Use fast stub shims for go, codesign, hdiutil, and xcrun so we can verify
	// Info.plist generation (including real plutil validation on macOS) and both
	// notarization skip & submit/staple flows quickly and deterministically.
	shimDir := t.TempDir()
	xcrunLog := filepath.Join(shimDir, "xcrun.log")

	writeExecutable(t, filepath.Join(shimDir, "go"), `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "env" && "${2:-}" == "GOARCH" ]]; then
  echo "arm64"
  exit 0
fi
out=""
while [[ $# -gt 0 ]]; do
  if [[ "$1" == "-o" ]]; then
    out="$2"
    shift 2
  else
    shift
  fi
done
if [[ -n "${out}" ]]; then
  printf '#!/bin/sh\necho "mote stub"\n' > "${out}"
  chmod 0755 "${out}"
fi
`)

	writeExecutable(t, filepath.Join(shimDir, "codesign"), `#!/usr/bin/env bash
exit 0
`)

	writeExecutable(t, filepath.Join(shimDir, "hdiutil"), `#!/usr/bin/env bash
set -euo pipefail
dmg="${@: -1}"
printf 'FAKE_DMG_PAYLOAD' > "${dmg}"
`)

	writeExecutable(t, filepath.Join(shimDir, "xcrun"), fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
printf '%%s\n' "$*" >> %q
if [[ "${1:-}" == "stapler" && "${2:-}" == "staple" ]]; then
  printf '_STAPLED' >> "$3"
fi
`, xcrunLog))

	baseEnv := filterEnv(os.Environ(),
		"APPLE_SIGNING_IDENTITY",
		"APPLE_ID",
		"APPLE_TEAM_ID",
		"APPLE_APP_SPECIFIC_PASSWORD",
		"PATH",
	)
	shimmedPath := shimDir + string(os.PathListSeparator) + os.Getenv("PATH")

	t.Run("URLSchemeAndSkipWhenCredentialsUnset", func(t *testing.T) {
		outDir := t.TempDir()
		_ = os.Remove(xcrunLog)

		cmd := exec.Command("bash", scriptPath,
			"--version", "v0.4.2",
			"--commit", "abc1234",
			"--arch", "arm64",
			"--out-dir", outDir,
		)
		cmd.Env = append(append([]string{}, baseEnv...), "PATH="+shimmedPath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("package_macos.sh failed: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "Skipping Apple notarization") {
			t.Errorf("expected notarization skip log line, got:\n%s", string(out))
		}
		if _, err := os.Stat(xcrunLog); !os.IsNotExist(err) {
			t.Errorf("xcrun should not have been invoked when credentials are unset")
		}

		plistPath := filepath.Join(outDir, "Mote.app", "Contents", "Info.plist")
		plistBytes, err := os.ReadFile(plistPath)
		if err != nil {
			t.Fatalf("read %s: %v", plistPath, err)
		}
		plistText := string(plistBytes)
		for _, want := range []string{
			"<key>CFBundleURLTypes</key>",
			"<key>CFBundleURLName</key>",
			"<string>io.github.lynrando.mote.url</string>",
			"<key>CFBundleTypeRole</key>",
			"<string>Editor</string>",
			"<key>CFBundleURLSchemes</key>",
			"<string>mote</string>",
		} {
			if !strings.Contains(plistText, want) {
				t.Errorf("Info.plist missing %q:\n%s", want, plistText)
			}
		}
		if strings.Contains(plistText, "com.lynran.mote.url") {
			t.Errorf("Info.plist unexpectedly contains legacy com.lynran.mote.url:\n%s", plistText)
		}

		if runtime.GOOS == "darwin" {
			if plutilPath, err := exec.LookPath("plutil"); err == nil {
				if lintOut, err := exec.Command(plutilPath, "-lint", plistPath).CombinedOutput(); err != nil {
					t.Fatalf("plutil -lint failed: %v\n%s", err, string(lintOut))
				}
				checks := map[string]string{
					"CFBundleURLTypes.0.CFBundleURLName":      "io.github.lynrando.mote.url",
					"CFBundleURLTypes.0.CFBundleTypeRole":     "Editor",
					"CFBundleURLTypes.0.CFBundleURLSchemes.0": "mote",
					"CFBundleShortVersionString":              "0.4.2",
				}
				for keyPath, want := range checks {
					gotBytes, err := exec.Command(plutilPath, "-extract", keyPath, "raw", "-o", "-", plistPath).CombinedOutput()
					if err != nil {
						t.Fatalf("plutil -extract %s failed: %v (%s)", keyPath, err, string(gotBytes))
					}
					if got := strings.TrimSpace(string(gotBytes)); got != want {
						t.Errorf("Info.plist %s = %q, want %q", keyPath, got, want)
					}
				}
			}
		}
	})

	t.Run("AutoNotarizeSkipsCleanlyWhenSigningIdentityUnsetOrAdHoc", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			identityEnv string
		}{
			{name: "unset", identityEnv: ""},
			{name: "empty", identityEnv: "APPLE_SIGNING_IDENTITY="},
			{name: "adhoc_dash", identityEnv: "APPLE_SIGNING_IDENTITY=-"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				outDir := t.TempDir()
				_ = os.Remove(xcrunLog)

				cmd := exec.Command("bash", scriptPath,
					"--version", "v0.4.2",
					"--commit", "abc1234",
					"--arch", "arm64",
					"--out-dir", outDir,
				)
				env := append(append([]string{}, baseEnv...),
					"PATH="+shimmedPath,
					"APPLE_ID=dev@lynran.com",
					"APPLE_TEAM_ID=TEAM123456",
					"APPLE_APP_SPECIFIC_PASSWORD=abcd-efgh-ijkl-mnop",
				)
				if tc.identityEnv != "" {
					env = append(env, tc.identityEnv)
				}
				cmd.Env = env

				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("expected clean skip (exit 0), got error: %v\n%s", err, string(out))
				}
				const wantWarn = "Skipping Apple notarization: APPLE_SIGNING_IDENTITY is not configured (ad-hoc signed builds cannot be notarized)"
				if !strings.Contains(string(out), wantWarn) {
					t.Errorf("output missing warning %q:\n%s", wantWarn, string(out))
				}
				if _, err := os.Stat(xcrunLog); !os.IsNotExist(err) {
					t.Errorf("xcrun should not be called when APPLE_SIGNING_IDENTITY is unset or ad-hoc")
				}
				if _, err := os.Stat(filepath.Join(outDir, "Mote-v0.4.2-darwin-arm64.dmg")); err != nil {
					t.Errorf("expected .dmg artifact to still be produced: %v", err)
				}
			})
		}
	})

	t.Run("ForceNotarizeFailsFastWhenSigningIdentityUnsetOrAdHoc", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			identityEnv string
		}{
			{name: "unset", identityEnv: ""},
			{name: "empty", identityEnv: "APPLE_SIGNING_IDENTITY="},
			{name: "adhoc_dash", identityEnv: "APPLE_SIGNING_IDENTITY=-"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				outDir := t.TempDir()
				_ = os.Remove(xcrunLog)

				cmd := exec.Command("bash", scriptPath,
					"--version", "v0.4.2",
					"--commit", "abc1234",
					"--arch", "arm64",
					"--notarize",
					"--out-dir", outDir,
				)
				env := append(append([]string{}, baseEnv...),
					"PATH="+shimmedPath,
					"APPLE_ID=dev@lynran.com",
					"APPLE_TEAM_ID=TEAM123456",
					"APPLE_APP_SPECIFIC_PASSWORD=abcd-efgh-ijkl-mnop",
				)
				if tc.identityEnv != "" {
					env = append(env, tc.identityEnv)
				}
				cmd.Env = env

				out, err := cmd.CombinedOutput()
				if err == nil {
					t.Fatalf("expected --notarize to fail fast without Developer ID signing, but exited 0:\n%s", string(out))
				}
				if !strings.Contains(string(out), "APPLE_SIGNING_IDENTITY") {
					t.Errorf("expected error mentioning APPLE_SIGNING_IDENTITY, got:\n%s", string(out))
				}
				if _, err := os.Stat(xcrunLog); !os.IsNotExist(err) {
					t.Errorf("xcrun should never be invoked when --notarize fails signing guard")
				}
			})
		}
	})

	t.Run("AutoNotarizeAndStapleWhenCredentialsSet", func(t *testing.T) {
		outDir := t.TempDir()
		_ = os.Remove(xcrunLog)

		cmd := exec.Command("bash", scriptPath,
			"--version", "v0.4.2",
			"--commit", "abc1234",
			"--arch", "arm64",
			"--out-dir", outDir,
		)
		cmd.Env = append(append([]string{}, baseEnv...),
			"PATH="+shimmedPath,
			"APPLE_SIGNING_IDENTITY=Developer ID Application: Lynran (TEAM123456)",
			"APPLE_ID=dev@lynran.com",
			"APPLE_TEAM_ID=TEAM123456",
			"APPLE_APP_SPECIFIC_PASSWORD=abcd-efgh-ijkl-mnop",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("package_macos.sh with notarization failed: %v\n%s", err, string(out))
		}

		loggedBytes, err := os.ReadFile(xcrunLog)
		if err != nil {
			t.Fatalf("expected xcrun to be invoked: %v", err)
		}
		logged := string(loggedBytes)
		dmgPath := filepath.Join(outDir, "Mote-v0.4.2-darwin-arm64.dmg")
		wantSubmit := fmt.Sprintf("notarytool submit %s --apple-id dev@lynran.com --team-id TEAM123456 --password abcd-efgh-ijkl-mnop --wait", dmgPath)
		wantStaple := fmt.Sprintf("stapler staple %s", dmgPath)
		if !strings.Contains(logged, wantSubmit) {
			t.Errorf("xcrun log missing notarytool submit:\ngot:  %s\nwant: %s", logged, wantSubmit)
		}
		if !strings.Contains(logged, wantStaple) {
			t.Errorf("xcrun log missing stapler staple:\ngot:  %s\nwant: %s", logged, wantStaple)
		}

		dmgBytes, err := os.ReadFile(dmgPath)
		if err != nil {
			t.Fatalf("read dmg: %v", err)
		}
		if string(dmgBytes) != "FAKE_DMG_PAYLOAD_STAPLED" {
			t.Errorf("dmg payload = %q, want stapled payload", string(dmgBytes))
		}
	})

	t.Run("SkipNotarizeFlagOverridesCredentials", func(t *testing.T) {
		outDir := t.TempDir()
		_ = os.Remove(xcrunLog)

		cmd := exec.Command("bash", scriptPath,
			"--version", "v0.4.2",
			"--commit", "abc1234",
			"--arch", "arm64",
			"--skip-notarize",
			"--out-dir", outDir,
		)
		cmd.Env = append(append([]string{}, baseEnv...),
			"PATH="+shimmedPath,
			"APPLE_SIGNING_IDENTITY=Developer ID Application: Lynran (TEAM123456)",
			"APPLE_ID=dev@lynran.com",
			"APPLE_TEAM_ID=TEAM123456",
			"APPLE_APP_SPECIFIC_PASSWORD=abcd-efgh-ijkl-mnop",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("package_macos.sh --skip-notarize failed: %v\n%s", err, string(out))
		}
		if _, err := os.Stat(xcrunLog); !os.IsNotExist(err) {
			t.Errorf("xcrun should not be called when --skip-notarize is passed")
		}
	})
}

func TestPackagingLinuxDebAndAppDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix bash packaging script execution skipped on Windows")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "scripts", "package_linux.sh")
	icon256Want, err := os.ReadFile(filepath.Join(repoRoot, "build", "icons", "mote-icon-256.png"))
	if err != nil {
		t.Fatalf("read mote-icon-256.png: %v", err)
	}
	icon512Want, err := os.ReadFile(filepath.Join(repoRoot, "build", "icons", "mote-icon-512.png"))
	if err != nil {
		t.Fatalf("read mote-icon-512.png: %v", err)
	}

	stubBin := filepath.Join(t.TempDir(), "mote-linux-stub")
	stubPayload := []byte("#!/bin/sh\necho 'mote linux test binary'\n")
	if err := os.WriteFile(stubBin, stubPayload, 0o755); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}

	for _, tc := range []struct {
		name             string
		arch             string
		forcePythonDeb   bool
		withAppImage     bool
		wantAppImageArch string
	}{
		{name: "amd64_without_appimage", arch: "amd64", forcePythonDeb: false, withAppImage: false},
		{name: "amd64_with_appimage", arch: "amd64", forcePythonDeb: false, withAppImage: true, wantAppImageArch: "x86_64"},
		{name: "arm64_python_ar_and_appimage", arch: "arm64", forcePythonDeb: true, withAppImage: true, wantAppImageArch: "aarch64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			artifactsFile := filepath.Join(t.TempDir(), "linux-artifacts.txt")
			env := filterEnv(os.Environ(), "APPIMAGE_EXTRACT_AND_RUN", "ARCH")
			if tc.forcePythonDeb {
				if _, err := exec.LookPath("python3"); err != nil {
					t.Skip("python3 not available for ar fallback test")
				}
				env = append(env, "MOTE_FORCE_PYTHON_DEB=1")
			}
			if tc.withAppImage {
				shimDir := t.TempDir()
				writeExecutable(t, filepath.Join(shimDir, "appimagetool"), `#!/usr/bin/env bash
set -euo pipefail
out="${@: -1}"
printf 'APPIMAGE_ARCH=%s\nAPPIMAGE_EXTRACT_AND_RUN=%s\nARGS=%s\n' \
  "${ARCH:-unset}" \
  "${APPIMAGE_EXTRACT_AND_RUN:-unset}" \
  "$*" > "${out}"
chmod 0755 "${out}"
`)
				env = append(filterEnv(env, "PATH"), "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			}

			cmd := exec.Command("bash", scriptPath,
				"--version", "v1.3.0",
				"--arch", tc.arch,
				"--bin", stubBin,
				"--out-dir", outDir,
				"--artifacts-file", artifactsFile,
			)
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("package_linux.sh failed: %v\n%s", err, string(out))
			}

			debPath := filepath.Join(outDir, fmt.Sprintf("mote_1.3.0_%s.deb", tc.arch))
			debBytes, err := os.ReadFile(debPath)
			if err != nil {
				t.Fatalf("read %s: %v", debPath, err)
			}

			arMembers := parseDebArArchive(t, debBytes)
			if got := string(arMembers["debian-binary"]); got != "2.0\n" {
				t.Fatalf("debian-binary = %q, want %q", got, "2.0\n")
			}

			controlFiles := parseTarGzEntries(t, arMembers["control.tar.gz"])
			controlEntry, ok := controlFiles["control"]
			if !ok {
				t.Fatalf("control.tar.gz missing control file (got keys: %v)", mapKeys(controlFiles))
			}
			controlText := string(controlEntry.data)
			for _, wantLine := range []string{
				"Package: mote",
				"Version: 1.3.0",
				"Section: editors",
				"Priority: optional",
				"Architecture: " + tc.arch,
				"Maintainer:",
				"Installed-Size:",
				"Description:",
			} {
				if !strings.Contains(controlText, wantLine) {
					t.Errorf("DEBIAN/control missing %q:\n%s", wantLine, controlText)
				}
			}

			dataFiles := parseTarGzEntries(t, arMembers["data.tar.gz"])
			binEntry, ok := dataFiles["usr/bin/mote"]
			if !ok {
				t.Fatalf("data.tar.gz missing usr/bin/mote (got keys: %v)", mapKeys(dataFiles))
			}
			if binEntry.mode&0o777 != 0o755 {
				t.Errorf("usr/bin/mote mode = %o, want 0755", binEntry.mode&0o777)
			}
			if !bytes.Equal(binEntry.data, stubPayload) {
				t.Errorf("usr/bin/mote payload mismatch")
			}
			if binEntry.uid != 0 || binEntry.gid != 0 {
				t.Errorf("usr/bin/mote owner = %d:%d, want 0:0", binEntry.uid, binEntry.gid)
			}

			desktopEntry, ok := dataFiles["usr/share/applications/mote.desktop"]
			if !ok {
				t.Fatalf("data.tar.gz missing usr/share/applications/mote.desktop")
			}
			desktopText := string(desktopEntry.data)
			for _, wantDesktop := range []string{
				"[Desktop Entry]",
				"Categories=Office;Utility;TextEditor;",
				"MimeType=text/markdown;text/x-markdown;x-scheme-handler/mote;",
				"Exec=/usr/bin/mote %U",
				"Icon=mote",
			} {
				if !strings.Contains(desktopText, wantDesktop) {
					t.Errorf("mote.desktop missing %q:\n%s", wantDesktop, desktopText)
				}
			}

			icon256Entry, ok := dataFiles["usr/share/icons/hicolor/256x256/apps/mote.png"]
			if !ok || !bytes.Equal(icon256Entry.data, icon256Want) {
				t.Errorf("usr/share/icons/hicolor/256x256/apps/mote.png missing or mismatched")
			}
			icon512Entry, ok := dataFiles["usr/share/icons/hicolor/512x512/apps/mote.png"]
			if !ok || !bytes.Equal(icon512Entry.data, icon512Want) {
				t.Errorf("usr/share/icons/hicolor/512x512/apps/mote.png missing or mismatched")
			}

			// Verify AppDir staging.
			appDir := filepath.Join(outDir, fmt.Sprintf("Mote-v1.3.0-linux-%s.AppDir", tc.arch))
			for _, rel := range []string{
				"AppRun",
				"mote.desktop",
				"mote.png",
				filepath.Join("usr", "bin", "mote"),
			} {
				st, err := os.Stat(filepath.Join(appDir, rel))
				if err != nil {
					t.Fatalf("missing AppDir entry %s: %v", rel, err)
				}
				if (rel == "AppRun" || strings.HasSuffix(rel, "mote")) && st.Mode().Perm()&0o111 == 0 {
					t.Errorf("AppDir entry %s mode = %o, want executable", rel, st.Mode().Perm())
				}
			}

			artifactsListBytes, err := os.ReadFile(artifactsFile)
			if err != nil {
				t.Fatalf("read artifacts file %s: %v", artifactsFile, err)
			}
			artifactsLines := strings.Split(strings.TrimSpace(string(artifactsListBytes)), "\n")

			if tc.withAppImage {
				appImagePath := filepath.Join(outDir, fmt.Sprintf("Mote-v1.3.0-linux-%s.AppImage", tc.arch))
				appImageInfo, err := os.Stat(appImagePath)
				if err != nil {
					t.Fatalf("expected AppImage at %s: %v", appImagePath, err)
				}
				if appImageInfo.Mode().Perm()&0o111 == 0 {
					t.Errorf("AppImage mode = %o, want executable", appImageInfo.Mode().Perm())
				}
				appImageBytes, err := os.ReadFile(appImagePath)
				if err != nil {
					t.Fatalf("read AppImage %s: %v", appImagePath, err)
				}
				appImageText := string(appImageBytes)
				if want := "APPIMAGE_ARCH=" + tc.wantAppImageArch; !strings.Contains(appImageText, want) {
					t.Errorf("AppImage output = %q, want %q", appImageText, want)
				}
				if !strings.Contains(appImageText, "APPIMAGE_EXTRACT_AND_RUN=1") {
					t.Errorf("AppImage output = %q, want APPIMAGE_EXTRACT_AND_RUN=1", appImageText)
				}
				if len(artifactsLines) != 2 || artifactsLines[0] != debPath || artifactsLines[1] != appImagePath {
					t.Errorf("artifacts file = %q, want [%s, %s]", artifactsLines, debPath, appImagePath)
				}
			} else if _, lookErr := exec.LookPath("appimagetool"); lookErr != nil {
				if len(artifactsLines) != 1 || artifactsLines[0] != debPath {
					t.Errorf("artifacts file = %q, want [%s]", artifactsLines, debPath)
				}
			}
		})
	}
}

func TestPackagingDistManifestsGenerator(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix bash manifest script execution skipped on Windows")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "scripts", "gen_dist_manifests.sh")

	const (
		darwinArm64SHA  = "11111111111111111111111111111111111111111111111111111111111111aa"
		darwinAmd64SHA  = "22222222222222222222222222222222222222222222222222222222222222BB"
		windowsAmd64SHA = "33333333333333333333333333333333333333333333333333333333333333cc"
		windowsArm64SHA = "44444444444444444444444444444444444444444444444444444444444444dd"
		cliWinAmd64SHA  = "99999999999999999999999999999999999999999999999999999999999999ff"
	)

	workDir := t.TempDir()
	sumsPath := filepath.Join(workDir, "SHA256SUMS.txt")
	sumsContent := strings.Join([]string{
		darwinArm64SHA + "  Mote-v0.6.1-darwin-arm64.dmg",
		darwinAmd64SHA + "  Mote-v0.6.1-darwin-amd64.dmg",
		cliWinAmd64SHA + "  mote-cli-v0.6.1-windows-amd64.zip",
		windowsAmd64SHA + "  mote-v0.6.1-windows-amd64.zip",
		windowsArm64SHA + "  mote-v0.6.1-windows-arm64.zip",
	}, "\n") + "\n"
	if err := os.WriteFile(sumsPath, []byte(sumsContent), 0o644); err != nil {
		t.Fatalf("write SHA256SUMS.txt: %v", err)
	}

	outDir := filepath.Join(workDir, "manifests")
	cmd := exec.Command("bash", scriptPath,
		"--version", "v0.6.1",
		"--checksums", sumsPath,
		"--out-dir", outDir,
		"--repo", "Lynrando/Mote",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gen_dist_manifests.sh failed: %v\n%s", err, string(out))
	}

	// 1. Validate Homebrew Cask.
	caskPath := filepath.Join(outDir, "homebrew", "Casks", "mote.rb")
	caskBytes, err := os.ReadFile(caskPath)
	if err != nil {
		t.Fatalf("read %s: %v", caskPath, err)
	}
	caskText := string(caskBytes)
	for _, want := range []string{
		`cask "mote" do`,
		`version "0.6.1"`,
		"on_arm do",
		`sha256 "` + strings.ToLower(darwinArm64SHA) + `"`,
		"on_intel do",
		`sha256 "` + strings.ToLower(darwinAmd64SHA) + `"`,
		`url "https://github.com/Lynrando/Mote/releases/download/v#{version}/Mote-v#{version}-darwin-#{arch}.dmg"`,
		`name "Mote"`,
		`desc "`,
		`homepage "https://github.com/Lynrando/Mote"`,
		`app "Mote.app"`,
		`binary "#{appdir}/Mote.app/Contents/MacOS/mote"`,
	} {
		if !strings.Contains(caskText, want) {
			t.Errorf("mote.rb missing %q:\n%s", want, caskText)
		}
	}
	if rubyPath, err := exec.LookPath("ruby"); err == nil {
		if rubyOut, err := exec.Command(rubyPath, "-c", caskPath).CombinedOutput(); err != nil {
			t.Errorf("ruby -c %s failed: %v\n%s", caskPath, err, string(rubyOut))
		}
	}

	// 2. Validate Winget multi-file manifests.
	versionYAMLPath := filepath.Join(outDir, "winget", "Lynrando.Mote.yaml")
	versionYAMLBytes, err := os.ReadFile(versionYAMLPath)
	if err != nil {
		t.Fatalf("read %s: %v", versionYAMLPath, err)
	}
	for _, want := range []string{
		"PackageIdentifier: Lynrando.Mote",
		"PackageVersion: 0.6.1",
		"DefaultLocale: en-US",
		"ManifestType: version",
	} {
		if !strings.Contains(string(versionYAMLBytes), want) {
			t.Errorf("Lynrando.Mote.yaml missing %q:\n%s", want, string(versionYAMLBytes))
		}
	}

	localeYAMLPath := filepath.Join(outDir, "winget", "Lynrando.Mote.locale.en-US.yaml")
	localeYAMLBytes, err := os.ReadFile(localeYAMLPath)
	if err != nil {
		t.Fatalf("read %s: %v", localeYAMLPath, err)
	}
	for _, want := range []string{
		"PackageIdentifier: Lynrando.Mote",
		"PackageVersion: 0.6.1",
		"PackageLocale: en-US",
		"PackageName: Mote",
		"License: MIT",
		"ManifestType: defaultLocale",
	} {
		if !strings.Contains(string(localeYAMLBytes), want) {
			t.Errorf("Lynrando.Mote.locale.en-US.yaml missing %q:\n%s", want, string(localeYAMLBytes))
		}
	}

	installerYAMLPath := filepath.Join(outDir, "winget", "Lynrando.Mote.installer.yaml")
	installerYAMLBytes, err := os.ReadFile(installerYAMLPath)
	if err != nil {
		t.Fatalf("read %s: %v", installerYAMLPath, err)
	}
	installerText := string(installerYAMLBytes)
	for _, want := range []string{
		"PackageIdentifier: Lynrando.Mote",
		"PackageVersion: 0.6.1",
		"InstallerType: zip",
		"NestedInstallerType: portable",
		"NestedInstallerFiles:",
		"RelativeFilePath: mote.exe",
		"PortableCommandAlias: mote",
		"Architecture: x64",
		"InstallerUrl: https://github.com/Lynrando/Mote/releases/download/v0.6.1/mote-v0.6.1-windows-amd64.zip",
		"InstallerSha256: " + strings.ToUpper(windowsAmd64SHA),
		"Architecture: arm64",
		"InstallerUrl: https://github.com/Lynrando/Mote/releases/download/v0.6.1/mote-v0.6.1-windows-arm64.zip",
		"InstallerSha256: " + strings.ToUpper(windowsArm64SHA),
		"ManifestType: installer",
	} {
		if !strings.Contains(installerText, want) {
			t.Errorf("Lynrando.Mote.installer.yaml missing %q:\n%s", want, installerText)
		}
	}
	if strings.Contains(installerText, strings.ToUpper(cliWinAmd64SHA)) {
		t.Errorf("Lynrando.Mote.installer.yaml mistakenly matched mote-cli checksum")
	}
}

type tarEntryData struct {
	mode int64
	uid  int
	gid  int
	data []byte
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("writeExecutable %s: %v", path, err)
	}
}

func filterEnv(env []string, dropKeys ...string) []string {
	drop := make(map[string]struct{}, len(dropKeys))
	for _, k := range dropKeys {
		drop[k] = struct{}{}
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if _, skip := drop[key]; !skip {
			out = append(out, kv)
		}
	}
	return out
}

func parseDebArArchive(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	const arMagic = "!<arch>\n"
	if len(raw) < len(arMagic) || string(raw[:len(arMagic)]) != arMagic {
		t.Fatalf(".deb missing ar magic header %q", arMagic)
	}
	members := make(map[string][]byte)
	off := len(arMagic)
	for off < len(raw) {
		if off+60 > len(raw) {
			t.Fatalf("truncated ar member header at offset %d", off)
		}
		hdr := raw[off : off+60]
		if string(hdr[58:60]) != "`\n" {
			t.Fatalf("invalid ar header magic %q at offset %d", string(hdr[58:60]), off)
		}
		name := strings.TrimRight(string(hdr[0:16]), " ")
		name = strings.TrimSuffix(name, "/")
		sizeStr := strings.TrimSpace(string(hdr[48:58]))
		size, err := strconv.Atoi(sizeStr)
		if err != nil || size < 0 {
			t.Fatalf("invalid ar member size %q for %q: %v", sizeStr, name, err)
		}
		off += 60
		if off+size > len(raw) {
			t.Fatalf("truncated ar member %q payload (need %d bytes at %d, len=%d)", name, size, off, len(raw))
		}
		members[name] = raw[off : off+size]
		off += size
		if size%2 == 1 {
			off++
		}
	}
	for _, required := range []string{"debian-binary", "control.tar.gz", "data.tar.gz"} {
		if _, ok := members[required]; !ok {
			t.Fatalf(".deb missing required ar member %q (found: %v)", required, mapKeysByteSlice(members))
		}
	}
	return members
}

func parseTarGzEntries(t *testing.T, gzBytes []byte) map[string]tarEntryData {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	entries := make(map[string]tarEntryData)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next: %v", err)
		}
		cleanName := strings.TrimPrefix(hdr.Name, "./")
		cleanName = strings.TrimSuffix(cleanName, "/")
		if cleanName == "" || hdr.Typeflag == tar.TypeDir {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar member %s: %v", hdr.Name, err)
		}
		entries[cleanName] = tarEntryData{
			mode: hdr.Mode,
			uid:  hdr.Uid,
			gid:  hdr.Gid,
			data: data,
		}
	}
	return entries
}

func mapKeys(m map[string]tarEntryData) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func mapKeysByteSlice(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
