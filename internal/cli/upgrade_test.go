package cli

import (
	"archive/tar"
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

	"github.com/Lynrando/Mote/internal/updater"
)

func buildCLITestTarGz(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
		t.Fatalf("WriteHeader: %v", err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatalf("Write: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestCLIUpgradeCheckAndApply(t *testing.T) {
	if !IsCLISubcommand("upgrade") {
		t.Fatal("IsCLISubcommand(\"upgrade\") = false, want true")
	}

	// Fake upgraded script that echoes success when invoked for `skill install`.
	newScript := []byte("#!/bin/sh\necho upgraded-ok \"$@\"\n")
	archiveName := "mote-cli-v0.0.2-darwin-arm64.tar.gz"
	archiveBytes := buildCLITestTarGz(t, "mote", newScript)
	sum := sha256.Sum256(archiveBytes)
	hashHex := hex.EncodeToString(sum[:])

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Lynrando/Mote/releases/latest":
			_ = json.NewEncoder(w).Encode(updater.ReleaseInfo{
				Tag:     "v0.0.2",
				Name:    "Mote v0.0.2",
				HTMLURL: "https://github.com/Lynrando/Mote/releases/tag/v0.0.2",
				Assets: []updater.ReleaseAsset{
					{Name: archiveName, DownloadURL: ts.URL + "/dl/" + archiveName, Size: int64(len(archiveBytes))},
					{Name: "SHA256SUMS.txt", DownloadURL: ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/" + archiveName:
			_, _ = w.Write(archiveBytes)
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", hashHex, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	tmpBinDir := t.TempDir()
	execPath := filepath.Join(tmpBinDir, "mote")
	if err := os.WriteFile(execPath, []byte("old-mote"), 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	dataDir := t.TempDir()

	newRunner := func() (*Runner, *bytes.Buffer, *bytes.Buffer) {
		var out, errOut bytes.Buffer
		return &Runner{
			In:         bytes.NewReader(nil),
			Out:        &out,
			ErrOut:     &errOut,
			StdinIsTTY: true,
			UpdaterClient: &updater.Client{
				Repo:           updater.DefaultRepo,
				APIBaseURL:     ts.URL,
				CurrentVersion: "v0.0.1",
				CLIOnly:        true,
				GOOS:           "darwin",
				GOARCH:         "arm64",
				ExecPath:       execPath,
				HTTPClient:     ts.Client(),
			},
		}, &out, &errOut
	}

	// 1. `mote upgrade --check --json` reports v0.0.2 available without replacing binary.
	r1, out1, _ := newRunner()
	if err := r1.Run(context.Background(), []string{"--data", dataDir, "upgrade", "--check", "--json"}); err != nil {
		t.Fatalf("upgrade --check --json: %v", err)
	}
	if !strings.Contains(out1.String(), `"update_available": true`) || !strings.Contains(out1.String(), `"v0.0.2"`) {
		t.Fatalf("unexpected upgrade --check output: %s", out1.String())
	}
	stillOld, _ := os.ReadFile(execPath)
	if string(stillOld) != "old-mote" {
		t.Fatalf("--check modified binary: %q", string(stillOld))
	}

	// 2. `mote upgrade --json` verifies SHA-256 and replaces binary atomically.
	r2, out2, _ := newRunner()
	if err := r2.Run(context.Background(), []string{"--data", dataDir, "upgrade", "--no-skill-sync", "--json"}); err != nil {
		t.Fatalf("upgrade --json: %v", err)
	}
	if !strings.Contains(out2.String(), `"updated": true`) || !strings.Contains(out2.String(), hashHex) {
		t.Fatalf("unexpected upgrade output: %s", out2.String())
	}
	gotNew, _ := os.ReadFile(execPath)
	if !bytes.Equal(gotNew, newScript) {
		t.Fatalf("binary not updated: got %q", string(gotNew))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(execPath)
		if err != nil {
			t.Fatalf("stat updated binary: %v", err)
		}
		if perm := info.Mode().Perm(); perm&0o111 == 0 {
			t.Fatalf("upgraded CLI binary is not executable: mode=%04o", perm)
		}
		t.Setenv("PATH", tmpBinDir)
		if _, err := exec.LookPath("mote"); err != nil {
			t.Fatalf("mote not discoverable on PATH after upgrade: %v", err)
		}
	}
}
