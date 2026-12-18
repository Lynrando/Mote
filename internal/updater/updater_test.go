package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCompareVersionsAndIsNewer(t *testing.T) {
	cases := []struct {
		cur, lat string
		newer    bool
	}{
		{"0.0.1", "v0.0.2", true},
		{"v0.0.1", "v0.0.1", false},
		{"v0.0.2", "v0.0.1", false},
		{"0.0.1-dev", "v0.0.1", true},
		{"v0.0.1-rc.1", "v0.0.1", true},
		{"v0.0.1-rc.1", "v0.0.1-rc.2", true},
		{"v0.0.1-rc.2", "v0.0.1-rc.10", true},
		{"v0.0.0-20261129152929-35565304cc79+dirty", "v0.0.1", true},
		{"v0.1.9", "v0.2.0", true},
		{"v1.0.0", "v0.9.9", false},
		{"v0.0.1", "not-a-semver", false},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.cur, tc.lat); got != tc.newer {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.cur, tc.lat, got, tc.newer)
		}
	}
}

func TestDetectInstallTarget(t *testing.T) {
	f, p := DetectInstallTarget("/Applications/Mote.app/Contents/MacOS/mote", "darwin", false)
	if f != FlavorDesktopApp || p != "/Applications/Mote.app" {
		t.Fatalf("macOS .app detection = (%s, %q), want (desktop_app, /Applications/Mote.app)", f, p)
	}

	f, p = DetectInstallTarget("/usr/local/bin/mote", "darwin", true)
	if f != FlavorCLIOnly || p != "/usr/local/bin/mote" {
		t.Fatalf("CLI-only detection = (%s, %q)", f, p)
	}

	f, p = DetectInstallTarget("/usr/local/bin/mote", "linux", false)
	if f != FlavorBinary || p != "/usr/local/bin/mote" {
		t.Fatalf("Linux binary detection = (%s, %q)", f, p)
	}
}

func buildTestTarGz(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar WriteHeader: %v", err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatalf("tar Write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func buildTestZip(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatalf("zip Create: %v", err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatalf("zip Write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestCheckAndApplyTarGzWithSHA256Verification(t *testing.T) {
	newBinContent := []byte("#!/bin/sh\necho mote-v0.0.2\n")
	archiveName := "mote-cli-v0.0.2-darwin-arm64.tar.gz"
	archiveBytes := buildTestTarGz(t, "mote", newBinContent)
	goodHash := sha256Hex(archiveBytes)

	tamperChecksum := false
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Lynrando/Mote/releases/latest":
			_ = json.NewEncoder(w).Encode(ReleaseInfo{
				Tag:     "v0.0.2",
				Name:    "Mote v0.0.2",
				HTMLURL: "https://github.com/Lynrando/Mote/releases/tag/v0.0.2",
				Body:    "Bug fixes and improvements",
				Assets: []ReleaseAsset{
					{Name: archiveName, DownloadURL: ts.URL + "/dl/" + archiveName, Size: int64(len(archiveBytes))},
					{Name: "SHA256SUMS.txt", DownloadURL: ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/" + archiveName:
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		case "/dl/SHA256SUMS.txt":
			h := goodHash
			if tamperChecksum {
				h = strings.Repeat("0", 64)
			}
			_, _ = fmt.Fprintf(w, "%s  %s\n", h, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	targetDir := t.TempDir()
	execPath := filepath.Join(targetDir, "mote")
	if err := os.WriteFile(execPath, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}

	client := &Client{
		Repo:           DefaultRepo,
		APIBaseURL:     ts.URL,
		CurrentVersion: "v0.0.1",
		CLIOnly:        true,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		ExecPath:       execPath,
		HTTPClient:     ts.Client(),
	}

	chk, err := client.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !chk.UpdateAvailable || chk.LatestVersion != "v0.0.2" || chk.Asset == nil || chk.Asset.Name != archiveName {
		t.Fatalf("unexpected CheckResult: %+v", chk)
	}

	// Tampered checksum MUST be rejected without modifying the existing binary.
	tamperChecksum = true
	if _, err := client.Apply(context.Background(), chk, nil); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	stillOld, _ := os.ReadFile(execPath)
	if string(stillOld) != "old-binary" {
		t.Fatalf("existing binary modified after checksum failure: %q", string(stillOld))
	}

	// Valid checksum atomically replaces binary and reports progress.
	tamperChecksum = false
	var lastDL, lastTotal int64
	res, err := client.Apply(context.Background(), chk, func(dl, total int64) {
		lastDL, lastTotal = dl, total
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.Method != ApplyMethodBinary || res.NewVersion != "v0.0.2" || res.SHA256 != goodHash {
		t.Fatalf("unexpected ApplyResult: %+v", res)
	}
	if lastDL != int64(len(archiveBytes)) || lastTotal != int64(len(archiveBytes)) {
		t.Fatalf("progress = (%d, %d), want (%d, %d)", lastDL, lastTotal, len(archiveBytes), len(archiveBytes))
	}

	gotBytes, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("read updated binary: %v", err)
	}
	if !bytes.Equal(gotBytes, newBinContent) {
		t.Fatalf("updated binary mismatch: got %q", string(gotBytes))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(execPath)
		if err != nil {
			t.Fatalf("stat updated binary: %v", err)
		}
		if perm := info.Mode().Perm(); perm&0o111 != 0o111 {
			t.Fatalf("updated binary lost executable bits: mode=%04o (want 0755)", perm)
		}
		t.Setenv("PATH", targetDir)
		found, err := exec.LookPath("mote")
		if err != nil || found != execPath {
			t.Fatalf("exec.LookPath(\"mote\") after upgrade = (%q, %v), want (%q, nil)", found, err, execPath)
		}
		out, err := exec.Command(execPath).Output()
		if err != nil {
			t.Fatalf("execute replaced binary: %v", err)
		}
		if !strings.Contains(string(out), "mote-v0.0.2") {
			t.Fatalf("unexpected replaced binary output: %q", string(out))
		}
	}
}

func TestExtractBinaryFromZip(t *testing.T) {
	payload := []byte("MZ-fake-windows-exe")
	zipBytes := buildTestZip(t, "mote.exe", payload)
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "mote-cli-v0.0.2-windows-amd64.zip")
	if err := os.WriteFile(zipPath, zipBytes, 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	outPath := filepath.Join(dir, "mote.exe")
	if err := extractBinaryFromZip(zipPath, "mote.exe", outPath); err != nil {
		t.Fatalf("extractBinaryFromZip: %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("extracted zip payload = %q, err=%v", string(got), err)
	}
}

func TestUpdateStateCooldown(t *testing.T) {
	t.Setenv(EnvNoUpdateCheck, "")
	dir := t.TempDir()
	now := time.Now()

	if !ShouldAutoCheck(dir, now, DefaultCheckInterval) {
		t.Fatal("expected ShouldAutoCheck == true when no state exists")
	}
	if err := SaveState(dir, State{LastCheckedUnix: now.Unix(), LastLatestTag: "v0.0.1"}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	if ShouldAutoCheck(dir, now.Add(time.Hour), DefaultCheckInterval) {
		t.Fatal("expected ShouldAutoCheck == false within cooldown")
	}
	if !ShouldAutoCheck(dir, now.Add(DefaultCheckInterval+time.Minute), DefaultCheckInterval) {
		t.Fatal("expected ShouldAutoCheck == true after cooldown")
	}

	t.Setenv(EnvNoUpdateCheck, "1")
	if ShouldAutoCheck(dir, now.Add(24*time.Hour), DefaultCheckInterval) {
		t.Fatal("expected ShouldAutoCheck == false when MOTE_NO_UPDATE_CHECK=1")
	}
}

func TestFindMacAppBundleElectronSidecar(t *testing.T) {
	cases := []struct {
		execPath string
		wantApp  string
		wantOK   bool
	}{
		{"/Applications/Mote.app/Contents/MacOS/mote", "/Applications/Mote.app", true},
		{"/Applications/Mote.app/Contents/MacOS/Mote", "/Applications/Mote.app", true},
		{"/Applications/Mote.app/Contents/Resources/bin/mote-sidecar", "/Applications/Mote.app", true},
		{"/Users/test/Applications/Mote.app/Contents/Resources/mote-sidecar", "/Users/test/Applications/Mote.app", true},
		{"/usr/local/bin/mote", "", false},
	}
	for _, tc := range cases {
		got, ok := FindMacAppBundle(tc.execPath)
		if ok != tc.wantOK || got != tc.wantApp {
			t.Errorf("FindMacAppBundle(%q) = (%q, %v), want (%q, %v)", tc.execPath, got, ok, tc.wantApp, tc.wantOK)
		}
	}
}

func TestHasMacOSBundleExecutableCaseSafe(t *testing.T) {
	// Electron macOS bundle ships Contents/MacOS/Mote
	electronApp := filepath.Join(t.TempDir(), "Mote.app")
	if err := os.MkdirAll(filepath.Join(electronApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if hasMacOSBundleExecutable(electronApp) {
		t.Fatal("expected false before executable exists")
	}
	if err := os.WriteFile(filepath.Join(electronApp, "Contents", "MacOS", "Mote"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !hasMacOSBundleExecutable(electronApp) {
		t.Fatal("expected true for Electron Contents/MacOS/Mote")
	}

	// Legacy standalone bundle ships Contents/MacOS/mote
	legacyApp := filepath.Join(t.TempDir(), "Legacy.app")
	if err := os.MkdirAll(filepath.Join(legacyApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyApp, "Contents", "MacOS", "mote"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !hasMacOSBundleExecutable(legacyApp) {
		t.Fatal("expected true for standalone Contents/MacOS/mote")
	}
}

func TestDetectLinuxAppImageTarget(t *testing.T) {
	f, p := DetectInstallTarget("/home/user/Applications/Mote.AppImage", "linux", false)
	if f != FlavorDesktopApp || p != "/home/user/Applications/Mote.AppImage" {
		t.Fatalf("Linux AppImage detection = (%s, %q)", f, p)
	}
	f2, p2 := DetectInstallTarget(`\home\user\Applications\Mote.AppImage`, "linux", false)
	if f2 != FlavorDesktopApp || p2 != "/home/user/Applications/Mote.AppImage" {
		t.Fatalf("Linux AppImage backslash-normalized detection = (%s, %q)", f2, p2)
	}
	want := ExpectedAssetName("v0.2.2", "linux", "amd64", FlavorDesktopApp)
	if want != "Mote-v0.2.2-linux-amd64.AppImage" {
		t.Fatalf("ExpectedAssetName Linux AppImage = %q", want)
	}
}
