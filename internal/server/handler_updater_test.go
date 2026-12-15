package server_test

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
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/updater"
)

func TestUpdateEndpointsStatusAndCheck(t *testing.T) {
	releaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v9.9.9",
			"name": "Mote v9.9.9",
			"body": "## What's New\n- Faster performance",
			"html_url": "https://github.com/Lynrando/Mote/releases/tag/v9.9.9",
			"assets": [
				{"name": "Mote-v9.9.9-darwin-arm64.dmg", "browser_download_url": "https://example.invalid/Mote.dmg", "size": 1024},
				{"name": "checksums.txt", "browser_download_url": "https://example.invalid/checksums.txt", "size": 64}
			]
		}`))
	}))
	defer releaseSrv.Close()

	cfg := config.Defaults()
	cfg.DataDir = t.TempDir()
	srv := server.New(server.Dependencies{Config: cfg, Version: "0.1.0"})
	c := updater.NewClient("0.1.0", false)
	c.APIBaseURL = releaseSrv.URL
	c.GOOS = "darwin"
	c.GOARCH = "arm64"
	c.ExecPath = "/Applications/Mote.app/Contents/MacOS/mote"
	srv.SetUpdaterClientForTest(c)

	// 1. GET /api/v1/update/status starts idle
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/update/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/update/status status=%d", rec.Code)
	}
	var st server.UpdateStatusDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if st.State != "idle" || st.CurrentVersion != "0.1.0" {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 2. POST /api/v1/update/check discovers v9.9.9
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/update/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/update/check status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal check: %v", err)
	}
	if st.State != "available" || !st.UpdateAvailable || st.LatestVersion != "v9.9.9" {
		t.Fatalf("unexpected check status: %+v", st)
	}
	if st.TargetPath != "/Applications/Mote.app" || st.Flavor != string(updater.FlavorDesktopApp) {
		t.Fatalf("expected target_path=/Applications/Mote.app & flavor=desktop_app, got %+v", st)
	}

	// 3. Auto-check within 6h cooldown skips remote check and returns existing snapshot cleanly.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/update/check?auto=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("auto check status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUpdateApplyManagedByHostReturnsTargetWithoutSpawning(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho v9.9.9\n")
	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "mote", Mode: 0o755, Size: int64(len(newBin))})
	_, _ = tw.Write(newBin)
	_ = tw.Close()
	_ = gz.Close()
	archiveBytes := tarBuf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	archiveHash := hex.EncodeToString(sum[:])
	archiveName := "mote-v9.9.9-linux-amd64.tar.gz"

	var releaseSrv *httptest.Server
	releaseSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Lynrando/Mote/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(updater.ReleaseInfo{
				Tag:     "v9.9.9",
				Name:    "Mote v9.9.9",
				HTMLURL: "https://github.com/Lynrando/Mote/releases/tag/v9.9.9",
				Assets: []updater.ReleaseAsset{
					{Name: archiveName, DownloadURL: releaseSrv.URL + "/dl/" + archiveName, Size: int64(len(archiveBytes))},
					{Name: "SHA256SUMS.txt", DownloadURL: releaseSrv.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/" + archiveName:
			_, _ = w.Write(archiveBytes)
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", archiveHash, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer releaseSrv.Close()

	execDir := t.TempDir()
	execPath := filepath.Join(execDir, "mote")
	if err := os.WriteFile(execPath, []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults()
	cfg.DataDir = t.TempDir()
	srv := server.New(server.Dependencies{Config: cfg, Version: "0.2.0"})
	c := updater.NewClient("0.2.0", false)
	c.APIBaseURL = releaseSrv.URL
	c.GOOS = "linux"
	c.GOARCH = "amd64"
	c.ExecPath = execPath
	c.HTTPClient = releaseSrv.Client()
	srv.SetUpdaterClientForTest(c)

	// Check -> Download -> Wait ready -> Apply with managed_by_host: true
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/update/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("check failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/update/download", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("download failed: %d %s", rec.Code, rec.Body.String())
	}

	var st server.UpdateStatusDTO
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/update/status", nil))
		_ = json.Unmarshal(rec.Body.Bytes(), &st)
		if st.State == "ready" || st.State == "error" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.State != "ready" || !st.RelaunchNeeded || st.TargetPath != execPath {
		t.Fatalf("unexpected ready status: %+v", st)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/update/apply", bytes.NewBufferString(`{"managed_by_host":true}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply managed_by_host failed: %d %s", rec.Code, rec.Body.String())
	}
	var applied server.UpdateStatusDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &applied); err != nil {
		t.Fatalf("unmarshal apply response: %v", err)
	}
	if !applied.RelaunchNeeded || applied.TargetPath != execPath || applied.Method != string(updater.ApplyMethodBinary) {
		t.Fatalf("unexpected apply response: %+v", applied)
	}
}
