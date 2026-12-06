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

func collectionPathRef(r *http.Request, key, queryOverrideKey string) string {
	if queryOverrideKey != "" {
		if q := strings.TrimSpace(r.URL.Query().Get(queryOverrideKey)); q != "" {
			return q
		}
	}
	raw := r.PathValue(key)
	if decoded, err := url.PathUnescape(raw); err == nil {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(raw)
}

// --- Collections CRUD ---

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	includeDeleted, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_deleted")))
	includeEmbedded, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_embedded")))
	vis, err := noteops.ParseVisibilityFilter(q.Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	cols, err := s.noteOps.ListCollectionsWithVisibility(r.Context(), includeDeleted, includeEmbedded, vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": cols})
}

func (s *Server) handleCreateCollection(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateCollectionInput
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
	col, err := s.noteOps.CreateCollection(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, col)
}

func (s *Server) handleGetCollection(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	col, err := s.noteOps.GetCollection(r.Context(), collectionPathRef(r, "id", "ref"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, col)
}

func (s *Server) handleUpdateCollection(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateDatabaseInput
	if len(bytes.TrimSpace(raw)) > 0 {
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
	}
	col, err := s.noteOps.UpdateCollection(r.Context(), collectionPathRef(r, "id", "ref"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, col)
}

func (s *Server) handleDeleteCollection(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	col, err := s.noteOps.DeleteCollection(r.Context(), collectionPathRef(r, "id", "ref"), permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if permanent {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": col.ID})
		return
	}
	writeJSON(w, http.StatusOK, col)
}

func (s *Server) handleRestoreCollection(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	col, err := s.noteOps.RestoreCollection(r.Context(), collectionPathRef(r, "id", "ref"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, col)
}

// --- Collection Properties ---

func (s *Server) handleListCollectionProperties(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	props, err := s.noteOps.ListCollectionProperties(r.Context(), collectionPathRef(r, "id", "ref"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"properties": props})
}

func (s *Server) handleCreateCollectionProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateCollectionPropertyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	prop, err := s.noteOps.CreateCollectionProperty(r.Context(), collectionPathRef(r, "id", "ref"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, prop)
}

func (s *Server) handleUpdateCollectionProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdateCollectionPropertyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	propRef := collectionPathRef(r, "propRef", "prop_ref")
	prop, err := s.noteOps.UpdateCollectionProperty(r.Context(), colRef, propRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prop)
}

func (s *Server) handleDeleteCollectionProperty(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	colRef := collectionPathRef(r, "id", "ref")
	propRef := collectionPathRef(r, "propRef", "prop_ref")
	prop, err := s.noteOps.DeleteCollectionProperty(r.Context(), colRef, propRef, permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      prop.ID,
		"name":    prop.Name,
	})
}

// --- Collection Views ---

func (s *Server) handleListCollectionViews(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	views, err := s.noteOps.ListCollectionViews(r.Context(), collectionPathRef(r, "id", "ref"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"views": views})
}

func (s *Server) handleCreateCollectionView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateCollectionViewInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	v, err := s.noteOps.CreateCollectionView(r.Context(), collectionPathRef(r, "id", "ref"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleUpdateCollectionView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdateCollectionViewInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	viewRef := collectionPathRef(r, "viewRef", "view_ref")
	v, err := s.noteOps.UpdateCollectionView(r.Context(), colRef, viewRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDuplicateCollectionView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Name string `json:"name"`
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
	colRef := collectionPathRef(r, "id", "ref")
	viewRef := collectionPathRef(r, "viewRef", "view_ref")
	v, err := s.noteOps.DuplicateCollectionView(r.Context(), colRef, viewRef, req.Name)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleReorderCollectionViews(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Views   []string `json:"views"`
		ViewIDs []string `json:"view_ids"`
		Order   []string `json:"order"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	refs := req.Views
	if len(refs) == 0 {
		refs = req.ViewIDs
	}
	if len(refs) == 0 {
		refs = req.Order
	}
	views, err := s.noteOps.ReorderCollectionViews(r.Context(), collectionPathRef(r, "id", "ref"), refs)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"views": views})
}

func (s *Server) handleDeleteCollectionView(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	colRef := collectionPathRef(r, "id", "ref")
	viewRef := collectionPathRef(r, "viewRef", "view_ref")
	v, err := s.noteOps.DeleteCollectionView(r.Context(), colRef, viewRef, permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      v.ID,
		"name":    v.Name,
	})
}

// --- Collection Records ---

func (s *Server) handleListCollectionRecords(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	viewRef := strings.TrimSpace(q.Get("view"))
	if viewRef == "" {
		viewRef = strings.TrimSpace(q.Get("view_id"))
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
	res, err := s.noteOps.ListCollectionRecords(r.Context(), collectionPathRef(r, "id", "ref"), viewRef, limit, offset)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetCollectionRecord(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	recordRef := collectionPathRef(r, "recordRef", "record_ref")
	rec, err := s.noteOps.GetCollectionRecord(r.Context(), colRef, recordRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleCreateCollectionRecord(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.CreateCollectionRecordInput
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
	rec, err := s.noteOps.CreateCollectionRecord(r.Context(), collectionPathRef(r, "id", "ref"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleUpsertCollectionRecords(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpsertCollectionRecordsInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.UpsertCollectionRecords(r.Context(), collectionPathRef(r, "id", "ref"), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateCollectionRecord(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.UpdateCollectionRecordInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	recordRef := collectionPathRef(r, "recordRef", "record_ref")
	rec, err := s.noteOps.UpdateCollectionRecord(r.Context(), colRef, recordRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleDeleteCollectionRecord(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	colRef := collectionPathRef(r, "id", "ref")
	recordRef := collectionPathRef(r, "recordRef", "record_ref")
	rec, err := s.noteOps.DeleteCollectionRecord(r.Context(), colRef, recordRef, permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if permanent {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": rec.ID})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// --- Collection Templates ---

func (s *Server) handleListCollectionTemplates(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	tpls, err := s.noteOps.ListCollectionTemplates(r.Context(), collectionPathRef(r, "id", "ref"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": tpls})
}

func (s *Server) handleGetCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	tplRef := collectionPathRef(r, "tplRef", "tpl_ref")
	tpl, err := s.noteOps.GetCollectionTemplate(r.Context(), colRef, tplRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tpl)
}

func (s *Server) handleCreateCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.CreateCollectionTemplateInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	colRef := collectionPathRef(r, "id", "ref")
	tpl, err := s.noteOps.CreateCollectionTemplate(r.Context(), colRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if detail, err := s.noteOps.GetCollectionTemplate(r.Context(), colRef, tpl.ID); err == nil && detail != nil {
		writeJSON(w, http.StatusCreated, detail)
		return
	}
	writeJSON(w, http.StatusCreated, noteops.BuildTemplateDetail(*tpl))
}

func (s *Server) handleUpdateCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateCollectionTemplateInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	colRef := collectionPathRef(r, "id", "ref")
	tplRef := collectionPathRef(r, "tplRef", "tpl_ref")
	tpl, err := s.noteOps.UpdateCollectionTemplate(r.Context(), colRef, tplRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if detail, err := s.noteOps.GetCollectionTemplate(r.Context(), colRef, tpl.ID); err == nil && detail != nil {
		writeJSON(w, http.StatusOK, detail)
		return
	}
	writeJSON(w, http.StatusOK, noteops.BuildTemplateDetail(*tpl))
}

func (s *Server) handleDuplicateCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	tplRef := collectionPathRef(r, "tplRef", "tpl_ref")
	tpl, err := s.noteOps.DuplicateCollectionTemplate(r.Context(), colRef, tplRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if detail, err := s.noteOps.GetCollectionTemplate(r.Context(), colRef, tpl.ID); err == nil && detail != nil {
		writeJSON(w, http.StatusCreated, detail)
		return
	}
	writeJSON(w, http.StatusCreated, noteops.BuildTemplateDetail(*tpl))
}

func (s *Server) handleSetDefaultCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	tplRef := collectionPathRef(r, "tplRef", "tpl_ref")
	tpl, err := s.noteOps.SetDefaultCollectionTemplate(r.Context(), colRef, tplRef)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if tpl == nil {
		writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
		return
	}
	if detail, err := s.noteOps.GetCollectionTemplate(r.Context(), colRef, tpl.ID); err == nil && detail != nil {
		writeJSON(w, http.StatusOK, detail)
		return
	}
	writeJSON(w, http.StatusOK, noteops.BuildTemplateDetail(*tpl))
}

func (s *Server) handleClearDefaultCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	colRef := collectionPathRef(r, "id", "ref")
	if _, err := s.noteOps.SetDefaultCollectionTemplate(r.Context(), colRef, ""); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
}

func (s *Server) handleDeleteCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	colRef := collectionPathRef(r, "id", "ref")
	tplRef := collectionPathRef(r, "tplRef", "tpl_ref")
	tpl, err := s.noteOps.DeleteCollectionTemplate(r.Context(), colRef, tplRef, permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      tpl.ID,
		"name":    tpl.Name,
	})
}

func (s *Server) handleInstantiateDefaultCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	s.handleInstantiateCollectionTemplateWithRef(w, r, "")
}

func (s *Server) handleInstantiateCollectionTemplate(w http.ResponseWriter, r *http.Request) {
	s.handleInstantiateCollectionTemplateWithRef(w, r, collectionPathRef(r, "tplRef", "tpl_ref"))
}

func (s *Server) handleInstantiateCollectionTemplateWithRef(w http.ResponseWriter, r *http.Request, tplRef string) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.InstantiateCollectionTemplateInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	colRef := collectionPathRef(r, "id", "ref")
	note, err := s.noteOps.InstantiateCollectionTemplate(r.Context(), colRef, tplRef, req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}
