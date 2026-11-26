package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (s *Server) handleListOrSearchNotes(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	scope := strings.TrimSpace(q.Get("scope"))
	folder := strings.TrimSpace(q.Get("folder"))
	tag := strings.TrimSpace(q.Get("tag"))

	var includeSub *bool
	if raw := strings.TrimSpace(q.Get("include_subfolders")); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil {
			includeSub = &b
		}
	}
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			offset = n
		}
	}

	var (
		res *noteops.NoteListResult
		err error
	)
	if query != "" {
		res, err = s.noteOps.SearchNotes(r.Context(), noteops.SearchNotesInput{
			Query:             query,
			Scope:             scope,
			Folder:            folder,
			IncludeSubfolders: includeSub,
			Tag:               tag,
			Limit:             limit,
			Offset:            offset,
		})
	} else {
		res, err = s.noteOps.ListNotes(r.Context(), noteops.ListNotesInput{
			Scope:             scope,
			Folder:            folder,
			IncludeSubfolders: includeSub,
			Tag:               tag,
			Limit:             limit,
			Offset:            offset,
		})
	}
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateNoteInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	note, err := s.noteOps.CreateNote(r.Context(), deviceID, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("id")
	note, err := s.noteOps.GetNote(r.Context(), noteID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleUpdateNoteMeta(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	var req noteops.UpdateNoteMetaInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	note, err := s.noteOps.UpdateNoteMeta(r.Context(), deviceID, noteID, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	note, err := s.noteOps.DeleteNote(r.Context(), deviceID, noteID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

type appendNoteReq struct {
	Text string `json:"text"`
}

func (s *Server) handleAppendNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	var req appendNoteReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	note, err := s.noteOps.AppendNote(r.Context(), deviceID, noteID, req.Text)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleRestoreNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := r.PathValue("id")
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	note, err := s.noteOps.RestoreNote(r.Context(), deviceID, noteID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	folders, err := s.noteOps.ListFolders(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	var req noteops.CreateFolderInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	folder, err := s.noteOps.CreateFolder(r.Context(), deviceID, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, folder)
}

func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if ref == "" {
		rawID := r.PathValue("id")
		if decoded, err := url.PathUnescape(rawID); err == nil {
			ref = decoded
		} else {
			ref = rawID
		}
	}
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))
	folder, err := s.noteOps.DeleteFolder(r.Context(), deviceID, ref)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	tags, err := s.noteOps.ListTags(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func writeNoteOpsError(w http.ResponseWriter, err error) {
	switch {
	case noteops.IsBadRequest(err):
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, noteops.ErrAmbiguousID):
		writeErrorJSON(w, http.StatusConflict, "ambiguous_id", err.Error())
	case errors.Is(err, noteops.ErrNotFound):
		writeErrorJSON(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
