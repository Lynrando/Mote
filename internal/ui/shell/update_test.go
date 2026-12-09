package shell

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/updater"
)

func buildShellUpdateTarGz(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
		t.Fatalf("tar WriteHeader: %v", err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatalf("tar Write: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}

func TestSettingsAutoUpdateFlowAndSidebarBadge(t *testing.T) {
	fx := newShellFixture(t)
	newBin := []byte("#!/bin/sh\necho mote-v0.0.2\n")
	archiveName := "mote-v0.0.2-darwin-arm64.tar.gz"
	archiveBytes := buildShellUpdateTarGz(t, "mote", newBin)
	sum := sha256.Sum256(archiveBytes)
	hashHex := hex.EncodeToString(sum[:])

	var mu sync.Mutex
	serveVersion := "v0.0.1"
	failAPI := false

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ver := serveVersion
		fail := failAPI
		mu.Unlock()

		if fail {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/repos/Lynrando/Mote/releases/latest":
			_ = json.NewEncoder(w).Encode(updater.ReleaseInfo{
				Tag:     ver,
				Name:    "Mote " + ver,
				HTMLURL: "https://github.com/Lynrando/Mote/releases/tag/" + ver,
				Assets: []updater.ReleaseAsset{
					{Name: archiveName, DownloadURL: ts.URL + "/dl/" + archiveName, Size: int64(len(archiveBytes))},
					{Name: "SHA256SUMS.txt", DownloadURL: ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/" + archiveName:
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", hashHex, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	execPath := filepath.Join(t.TempDir(), "mote")
	if err := os.WriteFile(execPath, []byte("old-mote"), 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}

	var relaunchedPath string
	var relaunchedFlavor updater.InstallFlavor
	var openedReleaseURL string

	client := &updater.Client{
		Repo:           updater.DefaultRepo,
		APIBaseURL:     ts.URL,
		CurrentVersion: "v0.0.1",
		CLIOnly:        false,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		ExecPath:       execPath,
		HTTPClient:     ts.Client(),
	}
	fx.app.ConfigureUpdater(client, func(targetPath string, flavor updater.InstallFlavor) {
		relaunchedPath = targetPath
		relaunchedFlavor = flavor
	})
	u := fx.app.updateState()
	u.mu.Lock()
	u.openURLFn = func(raw string) { openedReleaseURL = raw }
	u.mu.Unlock()

	fx.app.OpenSettingsSection(settingsSecSyncData)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Default Auto-check preference is true and toggles immediately on click (zero Save button).
	if !fx.settings.Get().AutoCheckUpdates {
		t.Fatal("expected AutoCheckUpdates default == true")
	}
	if !tt.HasText("Updates") || !tt.HasText("Mote v0.0.1") || !tt.HasText("Check for updates") {
		t.Fatalf("expected Updates row rendered in Settings, texts=%v", tt.Texts())
	}

	// Toggle Auto-check switch off and verify immediate persistence.
	if err := tt.Click("Auto-check"); err != nil {
		t.Fatalf("click Auto-check toggle: %v", err)
	}
	tt.Frame()
	if fx.settings.Get().AutoCheckUpdates {
		t.Fatal("expected AutoCheckUpdates persisted as false immediately after toggle")
	}

	// 2. Manual check when already on v0.0.1 -> "Mote v0.0.1 · Up to date", no sidebar badge.
	if err := tt.Click("Check for updates"); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("Mote v0.0.1 · Up to date")
	})
	if fx.app.sidebarUpdateBadge() != "" {
		t.Fatalf("expected empty sidebar badge when up to date, got %q", fx.app.sidebarUpdateBadge())
	}

	// 3. Honest error handling when GitHub API returns 502 (never claims Up to date).
	mu.Lock()
	failAPI = true
	mu.Unlock()
	if err := tt.Click("Check for updates"); err != nil {
		t.Fatalf("click Check for updates (error case): %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("unexpected GitHub API response: HTTP 502")
	})

	// 4. New release v0.0.2 becomes available -> Settings row & Sidebar badge reflect it.
	mu.Lock()
	failAPI = false
	serveVersion = "v0.0.2"
	mu.Unlock()
	if err := tt.Click("Check for updates"); err != nil {
		t.Fatalf("click Check for updates (v0.0.2): %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("Mote v0.0.1 · v0.0.2 available") && tt.HasText("Update to v0.0.2")
	})
	if got := fx.app.sidebarUpdateBadge(); got != "v0.0.2" {
		t.Fatalf("sidebarUpdateBadge() = %q, want v0.0.2", got)
	}

	// Clicking "Release notes ↗" opens the GitHub release URL.
	if err := tt.Click("Release notes ↗"); err != nil {
		t.Fatalf("click Release notes: %v", err)
	}
	if !strings.HasSuffix(openedReleaseURL, "/releases/tag/v0.0.2") {
		t.Fatalf("openedReleaseURL = %q, want .../releases/tag/v0.0.2", openedReleaseURL)
	}

	// Optional Retina screenshot export when MOTE_UPDATE_SCREENSHOT_DIR is set.
	if shotDir := strings.TrimSpace(os.Getenv("MOTE_UPDATE_SCREENSHOT_DIR")); shotDir != "" {
		tt.SetScale(2.0)
		fx.app.SetThemeMode(contracts.ThemeLight)
		tt.SetDark(false)
		tt.Frame()
		tt.Frame()
		writeTestPNG(t, shotDir, "settings_updates_available_light.png", tt.Image())
		fx.app.SetThemeMode(contracts.ThemeDark)
		tt.SetDark(true)
		tt.Frame()
		tt.Frame()
		writeTestPNG(t, shotDir, "settings_updates_available_dark.png", tt.Image())
		fx.app.SetThemeMode(contracts.ThemeLight)
		tt.SetDark(false)
		tt.SetScale(1.0)
		tt.Frame()
	}

	// 5. Click "Update to v0.0.2" -> downloads, verifies SHA-256, replaces binary, shows "Restart Mote".
	if err := tt.Click("Update to v0.0.2"); err != nil {
		t.Fatalf("click Update to v0.0.2: %v", err)
	}
	waitForCondition(t, 5*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("v0.0.2 installed · Restart to apply") && tt.HasText("Restart Mote")
	})
	if got := fx.app.sidebarUpdateBadge(); got != "Restart" {
		t.Fatalf("sidebarUpdateBadge() after install = %q, want Restart", got)
	}
	gotBin, err := os.ReadFile(execPath)
	if err != nil || !bytes.Equal(gotBin, newBin) {
		t.Fatalf("binary not replaced after desktop update: got %q err=%v", string(gotBin), err)
	}

	// 6. Click "Restart Mote" -> invokes registered relaunch hook with exact target path & flavor.
	if err := tt.Click("Restart Mote"); err != nil {
		t.Fatalf("click Restart Mote: %v", err)
	}
	if relaunchedPath != execPath || relaunchedFlavor != updater.FlavorBinary {
		t.Fatalf("relaunch callback = (%q, %s), want (%q, binary)", relaunchedPath, relaunchedFlavor, execPath)
	}
}
