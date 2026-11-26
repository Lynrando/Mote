package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

const readyCheckTimeout = 3 * time.Second

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
	defer cancel()

	var (
		wg          sync.WaitGroup
		dbErr       error
		storageErrs map[string]error
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		dbErr = s.store.Ping(ctx)
	}()
	go func() {
		defer wg.Done()
		storageErrs = s.registry.HealthCheckAll(ctx)
	}()
	wg.Wait()

	healthy := dbErr == nil
	dbStatus := "ok"
	if dbErr != nil {
		dbStatus = "error: " + dbErr.Error()
	}

	storageStatuses := make(map[string]string, len(storageErrs))
	for id, err := range storageErrs {
		if err != nil {
			healthy = false
			storageStatuses[id] = "error: " + err.Error()
		} else {
			storageStatuses[id] = "ok"
		}
	}

	status := http.StatusOK
	overall := "ok"
	if !healthy {
		status = http.StatusServiceUnavailable
		overall = "degraded"
	}

	writeJSON(w, status, map[string]any{
		"status":  overall,
		"db":      dbStatus,
		"storage": storageStatuses,
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	meta, err := s.store.GetInstanceMeta(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "meta_unavailable", err.Error())
		return
	}
	latestSeq, err := s.store.GetLatestSeq(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "cursor_unavailable", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"instance_id":       meta.InstanceID,
		"protocol_version":  1,
		"auth_mode":         s.cfg.AuthMode,
		"auth_required":     s.cfg.AuthMode != "none",
		"latest_server_seq": latestSeq,
		"min_available_seq": meta.MinAvailableSeq,
		"max_blob_bytes":    s.cfg.MaxBlobBytes(),
		"mcp_endpoint":      "/mcp",
	})
}

type registerDeviceReq struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

func (s *Server) handleDeviceRegister(w http.ResponseWriter, r *http.Request) {
	var req registerDeviceReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.DeviceID == "" {
		req.DeviceID = strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	}
	if req.DeviceID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "device_id is required")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "Unnamed Device"
	}
	if strings.TrimSpace(req.Platform) == "" {
		req.Platform = "web"
	}

	nowMs := time.Now().UnixMilli()
	if err := s.store.UpsertDevice(r.Context(), model.Device{
		ID:         req.DeviceID,
		Name:       strings.TrimSpace(req.Name),
		Platform:   strings.TrimSpace(req.Platform),
		LastSeenAt: nowMs,
		CreatedAt:  nowMs,
	}); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"server_time_ms": nowMs,
	})
}
