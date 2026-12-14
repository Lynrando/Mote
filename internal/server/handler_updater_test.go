package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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
}
