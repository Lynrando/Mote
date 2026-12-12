package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
)

const readyCheckTimeout = 3 * time.Second

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeErrorJSON(w, http.StatusNotFound, "not_found", "route not found")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	ver := s.version
	if ver == "" {
		ver = "0.1.0-dev"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app":     "mote",
		"mode":    "local",
		"ui":      "native",
		"version": ver,
		"endpoints": map[string]string{
			"meta":      "/api/v1/meta",
			"sync":      "/api/v1/sync/status",
			"workspace": "/api/v1/workspace",
			"events":    "/api/v1/events",
			"mcp":       "/mcp",
			"healthz":   "/healthz",
			"readyz":    "/readyz",
		},
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	payload := map[string]any{"ok": true}
	if s.cfg != nil && s.cfg.DataDir != "" {
		payload["data_dir"] = s.cfg.DataDir
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
	defer cancel()

	var (
		wg         sync.WaitGroup
		dbErr      error
		storageErr error
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		if s.store != nil {
			dbErr = s.store.Ping(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		if s.blobSvc != nil {
			storageErr = s.blobSvc.HealthCheck(ctx)
		}
	}()
	wg.Wait()

	healthy := dbErr == nil && storageErr == nil
	dbStatus := "ok"
	if dbErr != nil {
		dbStatus = "error: " + dbErr.Error()
	}
	storageStatus := "ok"
	if storageErr != nil {
		storageStatus = "error: " + storageErr.Error()
	}

	status := http.StatusOK
	if !healthy {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{
		"ok":      healthy,
		"db":      dbStatus,
		"storage": storageStatus,
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, _ *http.Request) {
	ver := s.version
	if ver == "" {
		ver = "0.1.0-dev"
	}
	syncSt := s.currentSyncStatus()
	payload := map[string]any{
		"app":          "mote",
		"mode":         "local",
		"version":      ver,
		"data_dir":     s.cfg.DataDir,
		"sync_enabled": syncSt.Enabled,
		"mcp_endpoint": "/mcp",
	}
	if syncSt.SyncDir != "" {
		payload["sync_dir"] = syncSt.SyncDir
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	ws, err := s.noteOps.GetWorkspace(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleGetDesktopSettings(w http.ResponseWriter, _ *http.Request) {
	if s.desktopSettings == nil {
		writeJSON(w, http.StatusOK, config.DefaultDesktopSettings())
		return
	}
	writeJSON(w, http.StatusOK, s.desktopSettings.Get())
}

func (s *Server) handlePatchDesktopSettings(w http.ResponseWriter, r *http.Request) {
	if s.desktopSettings == nil {
		s.desktopSettings = config.NewDesktopSettingsStore(s.cfg)
	}
	var patch config.DesktopSettingsPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&patch); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.desktopSettings.Update(patch)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_desktop_settings", err.Error())
		return
	}
	if s.broker != nil {
		s.broker.Publish(model.ChangeEvent{
			Entity: "desktop_settings",
			ID:     "default",
			Action: "upsert",
		})
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePostDesktopOpenURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	target, err := model.ParseDeepLink(rawURL)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_deep_link", err.Error())
		return
	}

	fn := s.getDesktopOpenURLHandler()
	if fn == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "desktop_unavailable", "no desktop UI window is attached to this Mote server")
		return
	}
	if err := fn(rawURL); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"opened": true,
		"url":    rawURL,
		"target": target,
	})
}
