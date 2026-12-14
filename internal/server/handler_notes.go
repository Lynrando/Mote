package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/export"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// --- Notes ---

func (s *Server) handleListOrSearchNotes(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	mode, err := noteops.ParseSearchMode(q.Get("mode"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	scope := strings.TrimSpace(q.Get("scope"))
	folder := strings.TrimSpace(q.Get("folder_id"))
	if folder == "" {
		folder = strings.TrimSpace(q.Get("folder"))
	}
	tag := strings.TrimSpace(q.Get("tag"))
	vis, err := noteops.ParseVisibilityFilter(q.Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}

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
	)
	if query != "" {
		res, err = s.noteOps.SearchNotes(r.Context(), noteops.SearchNotesInput{
			Query:             query,
			Mode:              mode,
			Scope:             scope,
			Folder:            folder,
			IncludeSubfolders: includeSub,
			Tag:               tag,
			Visibility:        vis,
			Limit:             limit,
			Offset:            offset,
		})
	} else {
		res, err = s.noteOps.ListNotes(r.Context(), noteops.ListNotesInput{
			Scope:             scope,
			Folder:            folder,
			IncludeSubfolders: includeSub,
			Tag:               tag,
			Visibility:        vis,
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
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	note, err := s.noteOps.CreateNote(r.Context(), req)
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
	note, err := s.noteOps.GetNote(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

type optionalStringField struct {
	Set   bool
	Value *string
}

func (f *optionalStringField) UnmarshalJSON(data []byte) error {
	f.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		f.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	f.Value = &s
	return nil
}

func (s *Server) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var payload struct {
		noteops.UpdateNoteInput
		FolderID   optionalStringField `json:"folder_id"`
		DatabaseID optionalStringField `json:"database_id"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req := payload.UpdateNoteInput
	if payload.FolderID.Set {
		req.HasFolderID = true
		req.FolderID = payload.FolderID.Value
	}
	if payload.DatabaseID.Set {
		req.HasDatabaseID = true
		req.DatabaseID = payload.DatabaseID.Value
	}

	note, err := s.noteOps.UpdateNote(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleAppendNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Content string `json:"content"`
		Text    string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	body := req.Content
	if body == "" {
		body = req.Text
	}
	note, err := s.noteOps.AppendNote(r.Context(), r.PathValue("id"), body)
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
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	note, err := s.noteOps.DeleteNote(r.Context(), r.PathValue("id"), permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if permanent {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": note.ID})
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleRestoreNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	note, err := s.noteOps.RestoreNote(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleGetNoteBacklinks(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	vis, err := noteops.ParseVisibilityFilter(r.URL.Query().Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	res, err := s.noteOps.GetBacklinksWithVisibility(r.Context(), noteRefFromRequest(r), vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetNoteUnlinkedMentions(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	vis, err := noteops.ParseVisibilityFilter(r.URL.Query().Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	res, err := s.noteOps.GetUnlinkedMentionsResult(r.Context(), noteRefFromRequest(r), vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLinkNoteMention(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		SourceNoteID string `json:"source_note_id"`
		SourceID     string `json:"source_id"`
		TargetNoteID string `json:"target_note_id"`
		TargetID     string `json:"target_id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	pathRef := strings.TrimSpace(noteRefFromRequest(r))
	srcRef := strings.TrimSpace(req.SourceNoteID)
	if srcRef == "" {
		srcRef = strings.TrimSpace(req.SourceID)
	}
	dstRef := strings.TrimSpace(req.TargetNoteID)
	if dstRef == "" {
		dstRef = strings.TrimSpace(req.TargetID)
	}
	if srcRef == "" && dstRef != "" {
		srcRef = pathRef
	} else if dstRef == "" && srcRef != "" {
		dstRef = pathRef
	}
	if srcRef == "" || dstRef == "" {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "target_note_id or source_note_id is required")
		return
	}

	updated, count, err := s.noteOps.LinkUnlinkedMention(r.Context(), srcRef, dstRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	resolvedTargetID := dstRef
	if tgt, gErr := s.noteOps.GetNote(r.Context(), dstRef); gErr == nil && tgt != nil {
		resolvedTargetID = tgt.ID
	}
	writeJSON(w, http.StatusOK, noteops.LinkMentionResult{
		Note:         updated,
		SourceNoteID: updated.ID,
		TargetNoteID: resolvedTargetID,
		LinkedCount:  count,
	})
}

func (s *Server) handleGetNoteHeadings(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	headings, err := s.noteOps.GetNoteHeadings(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"headings": headings})
}

func (s *Server) handleListNoteRevisions(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	revs, err := s.noteOps.ListNoteRevisions(r.Context(), noteRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revs})
}

func (s *Server) handleCreateNoteRevision(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	rev, err := s.noteOps.CreateNoteRevision(r.Context(), noteRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rev)
}

func (s *Server) handleGetNoteRevision(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	revID := r.PathValue("revId")
	if decoded, err := url.PathUnescape(revID); err == nil {
		revID = decoded
	}
	rev, err := s.noteOps.GetNoteRevision(r.Context(), noteRefFromRequest(r), revID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

func (s *Server) handleRestoreNoteRevision(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	revID := r.PathValue("revId")
	if decoded, err := url.PathUnescape(revID); err == nil {
		revID = decoded
	}
	note, backupRevID, err := s.noteOps.RestoreNoteRevisionWithBackup(r.Context(), noteRefFromRequest(r), revID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if backupRevID != "" {
		w.Header().Set("X-Mote-Backup-Revision-Id", backupRevID)
	}
	writeJSON(w, http.StatusOK, note)
}

// --- Folders ---

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	includeDeleted, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_deleted")))
	vis, err := noteops.ParseVisibilityFilter(q.Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	folders, err := s.noteOps.ListFoldersWithVisibility(r.Context(), includeDeleted, vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func (s *Server) handleGetFolder(w http.ResponseWriter, r *http.Request) {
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
	folder, err := s.noteOps.GetFolder(r.Context(), ref)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateFolderInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	folder, err := s.noteOps.CreateFolder(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, folder)
}

func (s *Server) handleUpdateFolder(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateFolderInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var keyProbe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keyProbe); err == nil {
		if _, ok := keyProbe["parent_id"]; ok {
			req.HasParentID = true
		}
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
	folder, err := s.noteOps.UpdateFolder(r.Context(), ref, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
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
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	folder, err := s.noteOps.DeleteFolder(r.Context(), ref, permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
}

func (s *Server) handleRestoreFolder(w http.ResponseWriter, r *http.Request) {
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
	folder, err := s.noteOps.RestoreFolder(r.Context(), ref)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
}

// --- Single Optional Database ---

func (s *Server) handleEnableDatabase(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.EnableDatabaseInput
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	dbRec, err := s.noteOps.EnableDatabase(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dbRec)
}

func (s *Server) handleUpdateDatabase(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdateDatabaseInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	dbRec, err := s.noteOps.UpdateDatabase(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dbRec)
}

func (s *Server) handleDisableDatabase(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	dbRec, err := s.noteOps.DisableDatabase(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dbRec)
}

// --- Properties & Note Property Values ---

func (s *Server) handleCreateProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreatePropertyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	prop, err := s.noteOps.CreateProperty(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, prop)
}

func (s *Server) handleUpdateProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdatePropertyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	prop, err := s.noteOps.UpdateProperty(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prop)
}

func (s *Server) handleDeleteProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	id := r.PathValue("id")
	if err := s.noteOps.DeleteProperty(r.Context(), id, permanent); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleSetNotePropertyValue(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.SetPropertyValueInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var keyProbe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keyProbe); err == nil {
		if _, ok := keyProbe["value"]; ok {
			req.HasValue = true
		}
	}
	pv, err := s.noteOps.SetNotePropertyValue(r.Context(), r.PathValue("id"), r.PathValue("propId"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pv)
}

func (s *Server) handleDeleteNotePropertyValue(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	propID := r.PathValue("propId")
	noteID, err := s.noteOps.DeleteNotePropertyValue(r.Context(), r.PathValue("id"), propID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":     true,
		"note_id":     noteID,
		"property_id": propID,
	})
}

// --- Views ---

func (s *Server) handleCreateView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateViewInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	v, err := s.noteOps.CreateView(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleUpdateView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdateViewInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	v, err := s.noteOps.UpdateView(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	id := r.PathValue("id")
	if err := s.noteOps.DeleteView(r.Context(), id, permanent); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// --- Search, Tags & Export ---

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	vis, err := noteops.ParseVisibilityFilter(r.URL.Query().Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	limit := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	res, err := s.noteOps.SearchDetailedWithMode(r.Context(), q, limit, vis, mode)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	vis, err := noteops.ParseVisibilityFilter(r.URL.Query().Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	tags, err := s.noteOps.ListTagsWithVisibility(r.Context(), vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleExportNote(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	format := strings.TrimSpace(q.Get("format"))
	theme := strings.TrimSpace(q.Get("theme"))

	noteID, filename, mimeType, data, err := export.ExportServiceNote(r.Context(), s.noteOps, s.blobSvc, noteRefFromRequest(r), format, theme)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q; filename*=UTF-8''%s`, filename, url.PathEscape(filename)))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if noteID != "" {
		w.Header().Set("X-Mote-Note-Id", noteID)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleExportNoteMD(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	filename, md, err := s.noteOps.ExportNoteMarkdown(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q; filename*=UTF-8''%s`, filename, url.PathEscape(filename)))
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, md)
}

func (s *Server) handleExportZip(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	includeTrash, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("include_trash")))
	var buf bytes.Buffer
	if err := s.noteOps.ExportWorkspaceZip(r.Context(), s.blobSvc, &buf, includeTrash); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	filename := fmt.Sprintf("mote-export-%s.zip", time.Now().Format("20060102"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleImportMarkdown(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "import payload exceeds limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.ImportMarkdownInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.ImportMarkdown(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleImportZip(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}

	const maxZipUploadBytes = 128 << 20 // 128 MiB
	folderRef := strings.TrimSpace(r.URL.Query().Get("folder_id"))
	if folderRef == "" {
		folderRef = strings.TrimSpace(r.URL.Query().Get("folder"))
	}

	var rawZip []byte
	ctHeader := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ctHeader)

	if strings.EqualFold(mediaType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxZipUploadBytes+(1<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(err, &maxBytesErr) {
					writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "zip archive exceeds upload limit")
					return
				}
				writeErrorJSON(w, http.StatusBadRequest, "invalid_multipart", err.Error())
				return
			}
			name := part.FormName()
			switch {
			case name == "folder_id" || name == "folder":
				if val, readErr := io.ReadAll(io.LimitReader(part, 4096)); readErr == nil && folderRef == "" {
					folderRef = strings.TrimSpace(string(val))
				}
			case (name == "file" || part.FileName() != "") && rawZip == nil:
				data, readErr := io.ReadAll(io.LimitReader(part, maxZipUploadBytes+1))
				if readErr != nil {
					_ = part.Close()
					writeErrorJSON(w, http.StatusBadRequest, "invalid_multipart", readErr.Error())
					return
				}
				if int64(len(data)) > maxZipUploadBytes {
					_ = part.Close()
					writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "zip archive exceeds upload limit")
					return
				}
				rawZip = data
			}
			_ = part.Close()
		}
		if len(rawZip) == 0 {
			writeErrorJSON(w, http.StatusBadRequest, "missing_file", "multipart form must include a zip \"file\" field")
			return
		}
	} else {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxZipUploadBytes))
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "zip archive exceeds upload limit")
				return
			}
			writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		rawZip = data
	}

	res, err := s.noteOps.ImportZipBytes(r.Context(), s.blobSvc, rawZip, folderRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeNoteOpsError(w http.ResponseWriter, err error) {
	switch {
	case noteops.IsBadRequest(err):
		writeErrorJSON(w, http.StatusBadRequest, noteops.BadRequestCode(err), err.Error())
	case errors.Is(err, noteops.ErrFolderCycle):
		writeErrorJSON(w, http.StatusBadRequest, "folder_cycle", err.Error())
	case errors.Is(err, noteops.ErrAmbiguousID):
		writeErrorJSON(w, http.StatusConflict, "ambiguous_id", err.Error())
	case errors.Is(err, noteops.ErrNotFound):
		writeErrorJSON(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
