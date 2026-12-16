package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	if err := dec.Decode(dst); err != nil {
		if err.Error() == "EOF" {
			return nil
		}
		return err
	}
	return nil
}

// --- Skills endpoints ---

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.ListSkills(r.Context(), "")
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.CreateSkillInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, err := s.noteOps.CreateSkill(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	detail, err := s.noteOps.GetSkill(r.Context(), slug, "")
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	var in noteops.UpdateSkillInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.noteOps.UpdateSkill(r.Context(), slug, in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"
	if err := s.noteOps.DeleteSkill(r.Context(), slug, permanent); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "slug": slug, "permanent": permanent})
}

func (s *Server) handleResetBuiltinSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	detail, err := s.noteOps.ResetBuiltinSkill(r.Context(), slug)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleSyncSkills(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.SyncSkillsInput
	if err := decodeOptionalJSON(w, r, 1<<20, &in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.SyncSkills(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetSkillSyncConfig(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	cfg, err := s.noteOps.GetSkillSyncConfig(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateSkillSyncConfig(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var cfg model.SkillSyncConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&cfg); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.noteOps.UpdateSkillSyncConfig(r.Context(), cfg)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Dir  string `json:"dir"`
		Slug string `json:"slug,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	detail, err := s.noteOps.ImportSkillDir(r.Context(), req.Dir, req.Slug)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

// --- Inbox endpoints ---

func (s *Server) handleListInbox(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	res, err := s.noteOps.ListInbox(r.Context(), noteops.ListInboxInput{
		State:  q.Get("state"),
		Query:  q.Get("q"),
		Tag:    q.Get("tag"),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCaptureInbox(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.CaptureInboxInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	detail, err := s.noteOps.CaptureInbox(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

func (s *Server) handleTriageInboxItem(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var in noteops.TriageInboxInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	detail, err := s.noteOps.TriageInboxItem(r.Context(), id, in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleSnoozeInboxItem(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Days int `json:"days"`
	}
	if err := decodeOptionalJSON(w, r, 64<<10, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	detail, err := s.noteOps.SnoozeInboxItem(r.Context(), id, req.Days)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleSweepInbox(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if err := decodeOptionalJSON(w, r, 64<<10, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if r.URL.Query().Get("dry_run") == "1" || r.URL.Query().Get("dry_run") == "true" {
		req.DryRun = true
	}
	res, err := s.noteOps.SweepInbox(r.Context(), req.DryRun)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetInboxPolicy(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	pol, err := s.noteOps.GetInboxPolicy(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pol)
}

func (s *Server) handleUpdateInboxPolicy(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	cur, err := s.noteOps.GetInboxPolicy(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	var patch struct {
		Enabled             *bool   `json:"enabled"`
		QuickNoteDefault    *bool   `json:"quick_note_default"`
		StaleAfterDays      *int    `json:"stale_after_days"`
		StaleTargetState    *string `json:"stale_target_state"`
		AutoDeleteAfterDays *int    `json:"auto_delete_after_days"`
		DeleteAfterDays     *int    `json:"delete_after_days"`
		DeleteMode          *string `json:"delete_mode"`
		ResetTimerOnEdit    *bool   `json:"reset_timer_on_edit"`
		ExemptFavorites     *bool   `json:"exempt_favorites"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&patch); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if patch.Enabled != nil {
		cur.Enabled = *patch.Enabled
	}
	if patch.QuickNoteDefault != nil {
		cur.QuickNoteDefault = *patch.QuickNoteDefault
	}
	if patch.StaleAfterDays != nil {
		cur.StaleAfterDays = *patch.StaleAfterDays
	}
	if patch.StaleTargetState != nil {
		cur.StaleTargetState = *patch.StaleTargetState
	}
	if patch.AutoDeleteAfterDays != nil {
		cur.AutoDeleteAfterDays = *patch.AutoDeleteAfterDays
	} else if patch.DeleteAfterDays != nil {
		cur.AutoDeleteAfterDays = *patch.DeleteAfterDays
	}
	if patch.DeleteMode != nil {
		cur.DeleteMode = *patch.DeleteMode
	}
	if patch.ResetTimerOnEdit != nil {
		cur.ResetTimerOnEdit = *patch.ResetTimerOnEdit
	}
	if patch.ExemptFavorites != nil {
		cur.ExemptFavorites = *patch.ExemptFavorites
	}
	updated, err := s.noteOps.UpdateInboxPolicy(r.Context(), cur)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// --- Workspace Lint endpoints ---

func (s *Server) handleLintWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		Scope string `json:"scope"`
	}
	if err := decodeOptionalJSON(w, r, 64<<10, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Scope) == "" {
		req.Scope = r.URL.Query().Get("scope")
	}
	report, err := s.noteOps.LintWorkspace(r.Context(), req.Scope)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleApplyLintFixes(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.ApplyLintFixesInput
	if err := decodeOptionalJSON(w, r, 512<<10, &in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.ApplyLintFixes(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Unified Agent Memory endpoints ---

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	pinnedOnly := q.Get("pinned") == "1" || q.Get("pinned") == "true"
	res, err := s.noteOps.ListMemories(r.Context(), noteops.ListMemoriesInput{
		Kind:        q.Get("kind"),
		Scope:       q.Get("scope"),
		Project:     q.Get("project"),
		SourceAgent: q.Get("agent"),
		Status:      q.Get("status"),
		PinnedOnly:  pinnedOnly,
		Query:       q.Get("q"),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRemember(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.RememberInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	item, err := s.noteOps.Remember(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleRecallMemories(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.RecallMemoriesInput
	if err := decodeOptionalJSON(w, r, 256<<10, &in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.RecallMemories(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetMemory(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	item, err := s.noteOps.GetMemory(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleUpdateMemory(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.UpdateMemoryInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	item, err := s.noteOps.UpdateMemory(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"
	if err := s.noteOps.DeleteMemory(r.Context(), id, permanent); err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id, "permanent": permanent})
}

func (s *Server) handleVerifyMemory(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	item, err := s.noteOps.VerifyMemory(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleSupersedeMemory(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.RememberInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	item, err := s.noteOps.SupersedeMemory(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleImportMemories(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.ImportExternalMemoriesInput
	if err := decodeOptionalJSON(w, r, 512<<10, &in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.ImportExternalMemories(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExportMemories(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var in noteops.ExportMemoriesInput
	if err := decodeOptionalJSON(w, r, 512<<10, &in); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.noteOps.ExportMemories(r.Context(), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Parity endpoints: Tags rename, Trash inventory, Workspace Status ---

func (s *Server) handleRenameTag(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	oldTag := strings.TrimSpace(r.PathValue("tag"))
	var req struct {
		NewTag string `json:"new_tag"`
		To     string `json:"to"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	target := strings.TrimSpace(req.NewTag)
	if target == "" {
		target = strings.TrimSpace(req.To)
	}
	res, err := s.noteOps.RenameTag(r.Context(), oldTag, target)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	vis := noteops.VisibilityExcludeHidden
	if r.URL.Query().Get("include_hidden") == "1" || r.URL.Query().Get("include_hidden") == "true" {
		vis = noteops.VisibilityAll
	}
	inv, err := s.noteOps.ListTrash(r.Context(), vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (s *Server) handleWorkspaceStatus(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	st, err := s.noteOps.GetWorkspaceStatus(r.Context())
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
