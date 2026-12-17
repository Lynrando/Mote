package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

type relayPrepareRequest struct {
	Endpoint string `json:"endpoint"`
	URL      string `json:"url"`
	Code     string `json:"code"`
}

type relayConnectRequest struct {
	Endpoint string `json:"endpoint"`
	URL      string `json:"url"`
	Code     string `json:"code,omitempty"`
	Token    string `json:"token,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

func writeRelayError(w http.ResponseWriter, defaultStatus int, defaultCode string, err error) {
	switch {
	case errors.Is(err, syncfolder.ErrRelayUnauthorized):
		writeErrorJSON(w, http.StatusUnauthorized, "relay_unauthorized", err.Error())
	case errors.Is(err, syncfolder.ErrRelayDisabled):
		writeErrorJSON(w, http.StatusBadRequest, "relay_disabled", err.Error())
	case errors.Is(err, syncfolder.ErrInvalidRelayInput):
		writeErrorJSON(w, http.StatusBadRequest, "invalid_relay_request", err.Error())
	default:
		writeErrorJSON(w, defaultStatus, defaultCode, err.Error())
	}
}

func (s *Server) currentRelayStatus() syncfolder.RelayStatus {
	if s.relayMgr != nil {
		return s.relayMgr.Status()
	}
	dataDir := ""
	if s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	return syncfolder.RelayStatusFromConfig(dataDir)
}

func (s *Server) handleGetRelayStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.currentRelayStatus())
}

func (s *Server) handlePostRelayPrepare(w http.ResponseWriter, r *http.Request) {
	if s.relayMgr == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "relay_unavailable", "peer relay manager is unavailable")
		return
	}
	var req relayPrepareRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(req.URL)
	}
	preview, err := s.relayMgr.PreparePair(r.Context(), endpoint, req.Code)
	if err != nil {
		writeRelayError(w, http.StatusBadGateway, "relay_prepare_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handlePostRelayConnect(w http.ResponseWriter, r *http.Request) {
	if s.relayMgr == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "relay_unavailable", "peer relay manager is unavailable")
		return
	}
	var req relayConnectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(req.URL)
	}
	code := strings.TrimSpace(req.Code)
	token := strings.TrimSpace(req.Token)
	if code == "" && token == "" {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_relay_request", "pairing code or token is required")
		return
	}

	var (
		res *syncfolder.RelayConnectResult
		err error
	)
	if code != "" {
		res, err = s.relayMgr.ConnectWithCode(r.Context(), endpoint, code, req.Mode)
	} else {
		res, err = s.relayMgr.ConnectWithToken(r.Context(), endpoint, token, req.Mode)
	}
	if err != nil {
		writeRelayError(w, http.StatusBadGateway, "relay_connect_failed", err)
		return
	}
	if s.broker != nil {
		s.broker.Publish(model.ChangeEvent{Entity: "relay", ID: "status", Action: "update"})
		s.broker.Publish(model.ChangeEvent{Entity: "workspace", ID: "sync", Action: "sync"})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePostRelayNow(w http.ResponseWriter, r *http.Request) {
	if s.relayMgr == nil || !s.relayMgr.Enabled() {
		writeErrorJSON(w, http.StatusBadRequest, "relay_disabled", syncfolder.ErrRelayDisabled.Error())
		return
	}
	rep, err := s.relayMgr.SyncNow(r.Context())
	if err != nil {
		writeRelayError(w, http.StatusBadGateway, "relay_sync_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, syncfolder.RelayConnectResult{
		Status: s.relayMgr.Status(),
		Report: rep,
	})
}

func (s *Server) handleDeleteRelay(w http.ResponseWriter, r *http.Request) {
	if s.relayMgr == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "relay_unavailable", "peer relay manager is unavailable")
		return
	}
	if err := s.relayMgr.Disconnect(r.Context()); err != nil {
		writeRelayError(w, http.StatusInternalServerError, "relay_disconnect_failed", err)
		return
	}
	if s.broker != nil {
		s.broker.Publish(model.ChangeEvent{Entity: "relay", ID: "status", Action: "update"})
	}
	writeJSON(w, http.StatusOK, syncfolder.RelayConnectResult{
		Status: s.relayMgr.Status(),
	})
}
