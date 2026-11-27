package server

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const readyCheckTimeout = 3 * time.Second

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
	writeJSON(w, http.StatusOK, map[string]any{
		"app":          "mote",
		"mode":         "local",
		"version":      ver,
		"data_dir":     s.cfg.DataDir,
		"mcp_endpoint": "/mcp",
	})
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
