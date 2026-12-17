package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

type syncConfigRequest struct {
	SyncDir        string                    `json:"sync_dir"`
	Enabled        *bool                     `json:"enabled,omitempty"`
	Passphrase     string                    `json:"passphrase,omitempty"`
	CredentialKind syncfolder.CredentialKind `json:"credential_kind,omitempty"`
}

type syncUnlockRequest struct {
	Credential     string                    `json:"credential"`
	CredentialKind syncfolder.CredentialKind `json:"credential_kind,omitempty"`
}

type syncPassphraseRequest struct {
	NewPassphrase  string `json:"new_passphrase"`
	RotateRecovery bool   `json:"rotate_recovery,omitempty"`
}

type syncActionResponse struct {
	Status      syncfolder.SyncStatus  `json:"status"`
	Report      *syncfolder.SyncReport `json:"report,omitempty"`
	RecoveryKey string                 `json:"recovery_key,omitempty"`
}

func makeSyncCredential(secret string, kind syncfolder.CredentialKind) syncfolder.UnlockCredential {
	return syncfolder.UnlockCredential{
		Kind:   kind,
		Secret: secret,
	}
}

func writeSyncError(w http.ResponseWriter, defaultStatus int, defaultCode string, err error) {
	switch {
	case errors.Is(err, syncfolder.ErrInvalidCredentials):
		writeErrorJSON(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
	case errors.Is(err, syncfolder.ErrSyncLocked):
		writeErrorJSON(w, http.StatusLocked, "sync_locked", err.Error())
	case errors.Is(err, syncfolder.ErrPassphraseRequired):
		writeErrorJSON(w, http.StatusBadRequest, "passphrase_required", err.Error())
	case errors.Is(err, syncfolder.ErrPassphraseTooShort):
		writeErrorJSON(w, http.StatusBadRequest, "invalid_passphrase", err.Error())
	default:
		writeErrorJSON(w, defaultStatus, defaultCode, err.Error())
	}
}

func (s *Server) currentSyncStatus() syncfolder.SyncStatus {
	if s.syncMgr != nil {
		return s.syncMgr.Status()
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	return syncfolder.StatusFromConfig(dataDir)
}

func (s *Server) handleGetSyncStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.currentSyncStatus())
}

func (s *Server) handlePostSyncInspect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SyncDir string `json:"sync_dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	norm, err := config.ValidateSyncDirCandidate(dataDir, req.SyncDir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"state": "invalid",
			"error": err.Error(),
		})
		return
	}
	insp := syncfolder.InspectSyncFolder(dataDir, norm)
	stateStr := "empty"
	switch insp.State {
	case syncfolder.VaultUnlocked:
		stateStr = "unlocked"
	case syncfolder.VaultLocked:
		stateStr = "locked"
	case syncfolder.VaultInvalid:
		stateStr = "invalid"
	}
	resp := map[string]any{
		"state":    stateStr,
		"sync_dir": norm,
	}
	if insp.VaultID != "" {
		resp["vault_id"] = insp.VaultID
	}
	if insp.Err != nil {
		resp["error"] = insp.Err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutSyncConfig(w http.ResponseWriter, r *http.Request) {
	var req syncConfigRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	disable := strings.TrimSpace(req.SyncDir) == "" || (req.Enabled != nil && !*req.Enabled)
	cred := makeSyncCredential(req.Passphrase, req.CredentialKind)

	// Mutual exclusion: enabling folder sync automatically disconnects active peer relay sync first.
	if !disable {
		if s.relayMgr != nil && s.relayMgr.Enabled() {
			if err := s.relayMgr.Disconnect(r.Context()); err != nil {
				writeRelayError(w, http.StatusInternalServerError, "relay_disconnect_failed", err)
				return
			}
			if s.broker != nil {
				s.broker.Publish(model.ChangeEvent{Entity: "relay", ID: "status", Action: "update"})
			}
		} else if s.relayMgr == nil && s.cfg != nil && strings.TrimSpace(s.cfg.DataDir) != "" {
			_ = config.RemoveRelayConfig(s.cfg.DataDir)
		}
	}

	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		if disable {
			if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{SyncDir: "", Enabled: false}); err != nil {
				writeErrorJSON(w, http.StatusBadRequest, "invalid_sync_config", err.Error())
				return
			}
			writeJSON(w, http.StatusOK, syncActionResponse{Status: s.currentSyncStatus()})
			return
		}
		_, recKey, err := syncfolder.ConfigureDiskSyncWithCredential(r.Context(), dataDir, req.SyncDir, cred, nil)
		if err != nil {
			writeSyncError(w, http.StatusBadRequest, "invalid_sync_config", err)
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{
			Status:      s.currentSyncStatus(),
			RecoveryKey: recKey,
		})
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

	rep, err := s.syncMgr.ReconfigureWithCredential(r.Context(), req.SyncDir, cred)
	if err != nil {
		writeSyncError(w, http.StatusBadRequest, "invalid_sync_config", err)
		return
	}
	recKey := ""
	if rep != nil {
		recKey = rep.RecoveryKey
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status:      s.syncMgr.Status(),
		Report:      rep,
		RecoveryKey: recKey,
	})
}

func (s *Server) handlePostSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.syncMgr == nil || !s.syncMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}
	s.syncMgr.InvalidateBlobCache()
	rep, err := s.syncMgr.SyncNow(r.Context())
	if err != nil {
		writeSyncError(w, http.StatusInternalServerError, "sync_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status: s.syncMgr.Status(),
		Report: rep,
	})
}

func (s *Server) handlePostSyncUnlock(w http.ResponseWriter, r *http.Request) {
	var req syncUnlockRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	cred := makeSyncCredential(req.Credential, req.CredentialKind)
	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		if err := syncfolder.UnlockDiskSyncWithCredential(r.Context(), dataDir, cred); err != nil {
			writeSyncError(w, http.StatusBadRequest, "sync_unlock_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{Status: s.currentSyncStatus()})
		return
	}
	if !s.syncMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}
	rep, err := s.syncMgr.Unlock(r.Context(), cred)
	if err != nil {
		writeSyncError(w, http.StatusBadRequest, "sync_unlock_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status: s.syncMgr.Status(),
		Report: rep,
	})
}

func (s *Server) handlePostSyncLock(w http.ResponseWriter, r *http.Request) {
	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		if err := syncfolder.LockDiskSync(dataDir); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "sync_lock_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{Status: s.currentSyncStatus()})
		return
	}
	if !s.syncMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}
	if err := s.syncMgr.Lock(r.Context()); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "sync_lock_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{Status: s.syncMgr.Status()})
}

func (s *Server) handlePostSyncPassphrase(w http.ResponseWriter, r *http.Request) {
	var req syncPassphraseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		newRecKey, err := syncfolder.ChangeDiskSyncPassphrase(r.Context(), dataDir, req.NewPassphrase, req.RotateRecovery, nil)
		if err != nil {
			writeSyncError(w, http.StatusBadRequest, "sync_passphrase_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{
			Status:      s.currentSyncStatus(),
			RecoveryKey: newRecKey,
		})
		return
	}
	if !s.syncMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}
	newRecKey, err := s.syncMgr.ChangePassphrase(r.Context(), req.NewPassphrase, req.RotateRecovery)
	if err != nil {
		writeSyncError(w, http.StatusBadRequest, "sync_passphrase_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{
		Status:      s.syncMgr.Status(),
		RecoveryKey: newRecKey,
	})
}

func (s *Server) handlePostSyncRecoveryAck(w http.ResponseWriter, _ *http.Request) {
	if s.syncMgr == nil {
		dataDir := ""
		if s.cfg != nil {
			dataDir = s.cfg.DataDir
		}
		if err := syncfolder.AcknowledgeDiskRecoveryKey(dataDir); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "sync_ack_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, syncActionResponse{Status: s.currentSyncStatus()})
		return
	}
	if err := s.syncMgr.AcknowledgeRecoveryKey(); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "sync_ack_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, syncActionResponse{Status: s.syncMgr.Status()})
}

func (s *Server) handlePostSyncGC(w http.ResponseWriter, r *http.Request) {
	var opts syncfolder.GCOptions
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&opts); err != nil && !errors.Is(err, io.EOF) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	mgr := s.syncMgr
	if mgr == nil {
		if sqlStore, ok := s.store.(*db.SQLStore); ok && s.cfg != nil {
			tmpMgr, err := syncfolder.OpenForDataDir(sqlStore, s.cfg.DataDir, nil)
			if err == nil && tmpMgr != nil {
				defer tmpMgr.Close()
				mgr = tmpMgr
			}
		}
	}
	if mgr == nil || !mgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "sync_disabled", "sync folder is not configured")
		return
	}

	rep, err := mgr.GC(r.Context(), opts)
	if err != nil {
		writeSyncError(w, http.StatusInternalServerError, "sync_gc_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
