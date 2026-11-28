package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func templateRefFromRequest(r *http.Request) string {
	if qRef := strings.TrimSpace(r.URL.Query().Get("ref")); qRef != "" {
		return qRef
	}
	raw := r.PathValue("id")
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	templates, err := s.noteOps.ListTemplates(r.Context(), scope)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.CreateTemplateInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	tpl, err := s.noteOps.CreateTemplate(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, tpl)
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	tpl, err := s.noteOps.GetTemplateDetail(r.Context(), templateRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tpl)
}

func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateTemplateInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tpl, err := s.noteOps.UpdateTemplate(r.Context(), templateRefFromRequest(r), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, noteops.BuildTemplateDetail(*tpl))
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	tpl, err := s.noteOps.DeleteTemplate(r.Context(), templateRefFromRequest(r), permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": tpl.ID})
}

func (s *Server) handleInstantiateTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.InstantiateTemplateInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	note, err := s.noteOps.InstantiateTemplate(r.Context(), templateRefFromRequest(r), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}
