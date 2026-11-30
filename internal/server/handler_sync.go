package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

type syncConfigRequest struct {
	SyncDir string `json:"sync_dir"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type syncActionResponse struct {
	Status syncfolder.SyncStatus  `json:"status"`
	Report *syncfolder.SyncReport `json:"report,omitempty"`
}

func (s *Server) currentSyncStatus() syncfolder.SyncStatus {
	if s.syncMgr != nil {
		return s.syncMgr.Status()
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	cfg := config.LoadSyncConfig(dataDir)
	devID, _ := config.LoadOrCreateDeviceID()
	st := syncfolder.SyncStatus{
		Enabled:      cfg.Enabled,
		SyncDir:      cfg.SyncDir,
		LocalDataDir: dataDir,
		DeviceID:     devID,
		State:        syncfolder.StateDisabled,
	}
	if cfg.Enabled {
		st.State = syncfolder.StateIdle
	}
	return st
}

func (s *Server) handleGetSyncStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.currentSyncStatus())
}

func (s *Server) handlePutSyncConfig(w http.ResponseWriter, r *http.Request) {
	var req syncConfigRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	disable := strings.TrimSpace(req.SyncDir) == "" || (req.Enabled != nil && !*req.Enabled)
	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		saveCfg := config.SyncConfig{
			SyncDir: strings.TrimSpace(req.SyncDir),
			Enabled: !disable,
		}
		if disable {
			saveCfg.SyncDir = ""
			saveCfg.Enabled = false
		}
		if _, err := config.SaveSyncConfig(dataDir, saveCfg); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_sync_config", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{Status: s.currentSyncStatus()})
		return
	}

	if disable {
		if err := s.syncMgr.Disconnect(r.Context()); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_sync_config", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{Status: s.syncMgr.Status()})
		return
	}

	rep, err := s.syncMgr.Reconfigure(r.Context(), req.SyncDir)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_sync_config", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status: s.syncMgr.Status(),
		Report: rep,
	})
}

func (s *Server) handlePostSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.syncMgr == nil || !s.syncMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}
	rep, err := s.syncMgr.SyncNow(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "sync_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status: s.syncMgr.Status(),
		Report: rep,
	})
}
