package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/crdt"
)

func (s *Server) handleCRDTAppendUpdate(w http.ResponseWriter, r *http.Request) {
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))

	var req crdt.AppendUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	resp, err := s.crdtSvc.AppendUpdate(r.Context(), noteID, deviceID, req)
	if err != nil {
		if crdt.IsBadRequest(err) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "crdt_update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCRDTGetState(w http.ResponseWriter, r *http.Request) {
	noteID := r.PathValue("id")
	var afterSeq int64
	if raw := strings.TrimSpace(r.URL.Query().Get("after_seq")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "after_seq must be a non-negative integer")
			return
		}
		afterSeq = n
	}

	resp, err := s.crdtSvc.GetState(r.Context(), noteID, afterSeq)
	if err != nil {
		if crdt.IsBadRequest(err) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "crdt_state_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCRDTSaveSnapshot(w http.ResponseWriter, r *http.Request) {
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))

	var req crdt.SaveSnapshotRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	resp, err := s.crdtSvc.SaveSnapshot(r.Context(), noteID, deviceID, req)
	if err != nil {
		if sc, ok := crdt.AsSnapshotConflict(err); ok {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":              "snapshot_conflict",
				"current_covers_seq": sc.CurrentCoversSeq,
			})
			return
		}
		if crdt.IsBadRequest(err) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "crdt_snapshot_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
