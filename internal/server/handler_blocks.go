package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func noteRefFromRequest(r *http.Request) string {
	if qRef := strings.TrimSpace(r.URL.Query().Get("ref")); qRef != "" {
		return qRef
	}
	raw := r.PathValue("id")
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func blockRefFromRequest(r *http.Request) string {
	if qRef := strings.TrimSpace(r.URL.Query().Get("block_ref")); qRef != "" {
		return qRef
	}
	raw := r.PathValue("blockRef")
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func (s *Server) handleListNoteBlocks(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.ListNoteBlocks(r.Context(), noteRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetNoteBlock(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.GetNoteBlock(r.Context(), noteRefFromRequest(r), blockRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleInsertNoteBlocks(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.InsertBlocksInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	res, err := s.noteOps.InsertNoteBlocks(r.Context(), noteRefFromRequest(r), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleUpdateNoteBlock(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateBlockInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.UpdateNoteBlock(r.Context(), noteRefFromRequest(r), blockRefFromRequest(r), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConvertNoteBlock(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req struct {
		TargetType string         `json:"target_type"`
		Type       string         `json:"type"`
		Attrs      map[string]any `json:"attrs"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	target := strings.TrimSpace(req.TargetType)
	if target == "" {
		target = strings.TrimSpace(req.Type)
	}
	res, err := s.noteOps.ConvertNoteBlock(r.Context(), noteRefFromRequest(r), blockRefFromRequest(r), target, req.Attrs)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMoveNoteBlock(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req struct {
		TargetBlock string `json:"target_block"`
		Target      string `json:"target"`
		Position    string `json:"position"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	target := strings.TrimSpace(req.TargetBlock)
	if target == "" {
		target = strings.TrimSpace(req.Target)
	}
	res, err := s.noteOps.MoveNoteBlock(r.Context(), noteRefFromRequest(r), blockRefFromRequest(r), target, req.Position)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteNoteBlock(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.DeleteNoteBlock(r.Context(), noteRefFromRequest(r), blockRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
