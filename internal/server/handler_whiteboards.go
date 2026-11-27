package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

// maxWhiteboardRequestBytes allows full 16 MiB scene_json + 256 KiB thumbnail_svg + JSON envelope overhead.
const maxWhiteboardRequestBytes = 20 << 20

func (s *Server) handleListWhiteboards(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	includeDeleted, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_deleted")))
	includeEmbedded, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_embedded")))

	items, err := s.noteOps.ListWhiteboards(r.Context(), includeDeleted, includeEmbedded)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"whiteboards": items})
}

func (s *Server) handleCreateWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWhiteboardRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "whiteboard payload exceeds limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.CreateWhiteboardInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	wb, err := s.noteOps.CreateWhiteboard(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wb)
}

func (s *Server) handleGetWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.GetWhiteboard(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleUpdateWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWhiteboardRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "whiteboard payload exceeds limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateWhiteboardInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var keyProbe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keyProbe); err == nil {
		if _, ok := keyProbe["folder_id"]; ok {
			req.HasFolderID = true
		}
	}

	wb, err := s.noteOps.UpdateWhiteboard(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleDeleteWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	wb, err := s.noteOps.DeleteWhiteboard(r.Context(), r.PathValue("id"), permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if permanent {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": wb.ID})
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleRestoreWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.RestoreWhiteboard(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleAttachNoteToWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		NoteID      string   `json:"note_id"`
		NoteIDCamel string   `json:"noteId"`
		X           *float64 `json:"x"`
		Y           *float64 `json:"y"`
		DisplayMode string   `json:"display_mode"`
		ModeCamel   string   `json:"displayMode"`
		Mode        string   `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	noteID := strings.TrimSpace(req.NoteID)
	if noteID == "" {
		noteID = strings.TrimSpace(req.NoteIDCamel)
	}
	mode := strings.TrimSpace(req.DisplayMode)
	if mode == "" {
		mode = strings.TrimSpace(req.ModeCamel)
	}
	if mode == "" {
		mode = strings.TrimSpace(req.Mode)
	}

	wb, err := s.noteOps.AttachNoteToWhiteboard(r.Context(), r.PathValue("id"), noteops.AttachNoteToWhiteboardInput{
		NoteID:      noteID,
		X:           req.X,
		Y:           req.Y,
		DisplayMode: mode,
	})
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleDetachNoteFromWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("noteId")
	if decoded, err := url.PathUnescape(noteID); err == nil {
		noteID = decoded
	}
	wb, err := s.noteOps.DetachNoteFromWhiteboard(r.Context(), r.PathValue("id"), noteID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}
