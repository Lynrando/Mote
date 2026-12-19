package noteops

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// InboxItem extends NoteSummary with computed lifecycle countdowns for the Memos-style Inbox UI & CLI/MCP.
type InboxItem struct {
	NoteSummary
	Markdown       string `json:"markdown,omitempty"`
	AgeDays        int    `json:"age_days"`
	DaysUntilStale *int   `json:"days_until_stale,omitempty"`
	DaysUntilTrash *int   `json:"days_until_trash,omitempty"`
	Exempt         bool   `json:"exempt"`
}

// ListInboxInput filters the Inbox stream.
type ListInboxInput struct {
	State  string `json:"state,omitempty"` // active | stale | all (default: all)
	Query  string `json:"query,omitempty"`
	Tag    string `json:"tag,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

// ListInboxResult summarizes Inbox items along with live stage counts and active policy.
type ListInboxResult struct {
	Items       []InboxItem       `json:"items"`
	Total       int               `json:"total"`
	ActiveCount int               `json:"active_count"`
	StaleCount  int               `json:"stale_count"`
	Policy      model.InboxPolicy `json:"policy"`
}

// CaptureInboxInput captures a zero-friction memo into Inbox.
type CaptureInboxInput struct {
	Title       string          `json:"title,omitempty"`
	ContentJSON json.RawMessage `json:"content_json,omitempty"`
	Content     string          `json:"content,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	Pinned      bool            `json:"pinned,omitempty"`
}

// TriageInboxInput describes an explicit triage transition on an Inbox item.
type TriageInboxInput struct {
	Action       string   `json:"action"` // move | archive | restore_active | snooze | trash | promote_memory
	Folder       string   `json:"folder,omitempty"`
	Collection   string   `json:"collection,omitempty"`
	Title        string   `json:"title,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	SnoozeDays   int      `json:"snooze_days,omitempty"`
	MemoryKind   string   `json:"memory_kind,omitempty"`
	MemoryScope  string   `json:"memory_scope,omitempty"`
	MemoryProj   string   `json:"memory_project,omitempty"`
}

// InboxSweepResult reports items transitioned or soft-deleted during an Inbox lifecycle sweep.
type InboxSweepResult struct {
	DryRun          bool     `json:"dry_run"`
	TransitionedIDs []string `json:"transitioned_ids"`
	TrashedIDs      []string `json:"trashed_ids"`
	SkippedExempt   int      `json:"skipped_exempt"`
	Policy          model.InboxPolicy `json:"policy"`
}

// GetInboxPolicy loads the synced Inbox two-stage lifecycle policy (falling back to defaults).
func (s *Service) GetInboxPolicy(ctx context.Context) (model.InboxPolicy, error) {
	pol := model.DefaultInboxPolicy()
	prefs, err := s.ListWorkspacePrefs(ctx)
	if err != nil {
		return pol, err
	}
	if row, ok := prefs[prefKeyInboxPolicy]; ok && strings.TrimSpace(row.ValueJSON) != "" {
		_ = json.Unmarshal([]byte(row.ValueJSON), &pol)
	}
	return normalizeInboxPolicy(pol), nil
}

// UpdateInboxPolicy validates, updates, and persists the synced Inbox lifecycle policy.
// Disabling automatic transitions (enabled=false, stale_after_days<1, or auto_delete_after_days<1) is rejected.
func (s *Service) UpdateInboxPolicy(ctx context.Context, patch model.InboxPolicy) (model.InboxPolicy, error) {
	if err := validateInboxPolicy(patch); err != nil {
		return model.InboxPolicy{}, err
	}
	pol := normalizeInboxPolicy(patch)
	raw, err := json.Marshal(pol)
	if err != nil {
		return pol, err
	}
	if _, err := s.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{
			Key:       prefKeyInboxPolicy,
			ValueJSON: string(raw),
			UpdatedAt: s.nowMs(),
		},
	}, nil); err != nil {
		return pol, err
	}
	return pol, nil
}

func validateInboxPolicy(p model.InboxPolicy) error {
	if !p.Enabled {
		return &BadRequestError{Message: "inbox auto-lifecycle cannot be disabled"}
	}
	if p.StaleAfterDays < 1 {
		return &BadRequestError{Message: "stale_after_days must be at least 1 day (Inbox auto-transitions cannot be turned off)"}
	}
	if p.AutoDeleteAfterDays < 1 {
		return &BadRequestError{Message: "auto_delete_after_days must be at least 1 day (Inbox auto-transitions cannot be turned off)"}
	}
	return nil
}

func normalizeInboxPolicy(p model.InboxPolicy) model.InboxPolicy {
	defaults := model.DefaultInboxPolicy()
	p.Enabled = true
	if p.StaleAfterDays < 1 {
		p.StaleAfterDays = defaults.StaleAfterDays
	}
	if p.AutoDeleteAfterDays < 1 {
		p.AutoDeleteAfterDays = defaults.AutoDeleteAfterDays
	}
	if p.StaleTargetState == "" {
		p.StaleTargetState = model.InboxStateStale
	}
	if p.DeleteMode != "permanent" {
		p.DeleteMode = "trash"
	}
	return p
}

// ListInbox returns all non-deleted memos in the Inbox system folder with live lifecycle countdowns.
func (s *Service) ListInbox(ctx context.Context, in ListInboxInput) (*ListInboxResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	pol, err := s.GetInboxPolicy(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	stateFilter := strings.ToLower(strings.TrimSpace(in.State))
	if stateFilter == "" {
		stateFilter = "all"
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	tagFilter := model.NormalizeTagLabel(in.Tag)
	nowMs := s.nowMs()

	type inboxCandidate struct {
		sum  NoteSummary
		meta model.Note
	}
	var (
		candidates  []inboxCandidate
		activeCount int
		staleCount  int
	)

	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID != nil || n.FolderID == nil || *n.FolderID != model.SysFolderInboxID {
			continue
		}
		st := effectiveInboxState(n)
		if st == model.InboxStateStale {
			staleCount++
		} else {
			activeCount++
		}
		if stateFilter != "all" && !matchesInboxStateFilter(st, stateFilter) {
			continue
		}
		sum := ws.buildNoteSummary(n)
		sum.InboxState = st
		if tagFilter != "" {
			hasTag := false
			for _, t := range sum.Tags {
				if model.NormalizeTagLabel(t) == tagFilter {
					hasTag = true
					break
				}
			}
			if !hasTag {
				continue
			}
		}
		candidates = append(candidates, inboxCandidate{sum: sum, meta: n})
	}

	var fullByID map[string]model.Note
	if q != "" && len(candidates) > 0 {
		candIDs := make([]string, len(candidates))
		for i, c := range candidates {
			candIDs[i] = c.meta.ID
		}
		fullByID, err = s.loadFullNotesByIDs(ctx, candIDs)
		if err != nil {
			return nil, err
		}
		filtered := candidates[:0]
		for _, c := range candidates {
			full := c.meta
			if fn, ok := fullByID[c.meta.ID]; ok {
				full = fn
			}
			hay := strings.ToLower(full.Title + "\n" + full.PlainText + "\n" + full.Excerpt)
			if !strings.Contains(hay, q) {
				continue
			}
			filtered = append(filtered, c)
		}
		candidates = filtered
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].sum.Pinned != candidates[j].sum.Pinned {
			return candidates[i].sum.Pinned
		}
		if candidates[i].sum.CreatedAt != candidates[j].sum.CreatedAt {
			return candidates[i].sum.CreatedAt > candidates[j].sum.CreatedAt
		}
		return candidates[i].sum.ID > candidates[j].sum.ID
	})

	total := len(candidates)
	limit, offset := clampPagination(in.Limit, in.Offset)
	if in.Limit <= 0 {
		limit = 100
	}
	start := min(offset, total)
	end := min(offset+limit, total)
	page := candidates[start:end]

	if fullByID == nil && len(page) > 0 {
		pageIDs := make([]string, len(page))
		for i, c := range page {
			pageIDs[i] = c.meta.ID
		}
		fullByID, err = s.loadFullNotesByIDs(ctx, pageIDs)
		if err != nil {
			return nil, err
		}
	}

	items := make([]InboxItem, 0, len(page))
	for _, c := range page {
		full := c.meta
		if fn, ok := fullByID[c.meta.ID]; ok {
			full = fn
		}
		items = append(items, buildInboxItem(c.sum, full, pol, nowMs))
	}

	return &ListInboxResult{
		Items:       items,
		Total:       total,
		ActiveCount: activeCount,
		StaleCount:  staleCount,
		Policy:      pol,
	}, nil
}

func matchesInboxStateFilter(st, filter string) bool {
	for _, part := range strings.Split(filter, ",") {
		p := strings.TrimSpace(part)
		if p == "all" || p == st {
			return true
		}
		if (p == "archived" || p == "expiring") && st == model.InboxStateStale {
			return true
		}
	}
	return false
}

func effectiveInboxState(n model.Note) string {
	if strings.EqualFold(strings.TrimSpace(n.InboxState), model.InboxStateStale) {
		return model.InboxStateStale
	}
	return model.InboxStateActive
}

func buildInboxItem(sum NoteSummary, n model.Note, pol model.InboxPolicy, nowMs int64) InboxItem {
	const dayMs = int64(24 * time.Hour / time.Millisecond)
	entered := n.CreatedAt
	if n.InboxEnteredAt != nil && *n.InboxEnteredAt > 0 {
		entered = *n.InboxEnteredAt
	}
	stageAt := entered
	if n.InboxStageChangedAt != nil && *n.InboxStageChangedAt > 0 {
		stageAt = *n.InboxStageChangedAt
	}

	ageDays := int(max(0, (nowMs-entered)/dayMs))
	exempt := pol.ExemptFavorites && bool(n.Pinned)

	item := InboxItem{
		NoteSummary: sum,
		AgeDays:     ageDays,
		Exempt:      exempt,
	}
	if len(n.ContentJSON) > 0 {
		// Render real Markdown so Memos cards can display interactive - [ ] task lists and mote-blob images.
		md := strings.TrimSpace(tiptap.DocToMarkdown(n.ContentJSON))
		if md == "" {
			md = strings.TrimSpace(n.PlainText)
		}
		item.Markdown = md
	}

	if pol.Enabled && !exempt {
		stageElapsedDays := int(max(0, (nowMs-stageAt)/dayMs))
		if sum.InboxState == model.InboxStateActive && pol.StaleAfterDays > 0 {
			rem := max(0, pol.StaleAfterDays-stageElapsedDays)
			item.DaysUntilStale = &rem
		}
		if sum.InboxState == model.InboxStateStale && pol.AutoDeleteAfterDays > 0 {
			rem := max(0, pol.AutoDeleteAfterDays-stageElapsedDays)
			item.DaysUntilTrash = &rem
		}
	}
	return item
}

// CaptureInbox creates a fast Memos-style note directly inside SysFolderInboxID.
func (s *Service) CaptureInbox(ctx context.Context, in CaptureInboxInput) (*NoteDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	body := strings.TrimSpace(in.Content)
	title := strings.TrimSpace(in.Title)
	hasJSON := len(in.ContentJSON) > 0 && string(in.ContentJSON) != "null"
	if title == "" && body == "" && !hasJSON {
		return nil, &BadRequestError{Message: "inbox capture requires content or title"}
	}
	inboxID := model.SysFolderInboxID
	return s.CreateNote(ctx, CreateNoteInput{
		Title:       title,
		ContentJSON: in.ContentJSON,
		Content:     in.Content,
		FolderID:    &inboxID,
		Tags:        in.Tags,
		Pinned:      model.FlexBool(in.Pinned),
	})
}

// SnoozeInboxItem resets an Inbox item back to active and extends its timer by snoozeDays (default: policy.StaleAfterDays or 7).
func (s *Service) SnoozeInboxItem(ctx context.Context, idOrPrefix string, snoozeDays int) (*NoteDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	ws, existing, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}
	if existing.FolderID == nil || *existing.FolderID != model.SysFolderInboxID {
		return nil, &BadRequestError{Message: "note is not in Inbox"}
	}
	nowMs := s.nowMs()
	if snoozeDays < 0 {
		snoozeDays = 0
	}
	updated := *existing
	updated.InboxState = model.InboxStateActive
	stageTs := nowMs
	if snoozeDays > 0 {
		// Push stage timestamp forward modestly if caller explicitly requests extra days beyond policy window.
		pol, _ := s.GetInboxPolicy(ctx)
		if pol.StaleAfterDays > 0 && snoozeDays > pol.StaleAfterDays {
			extraDays := snoozeDays - pol.StaleAfterDays
			stageTs = nowMs + int64(extraDays)*int64(24*time.Hour/time.Millisecond)
		}
	}
	updated.InboxStageChangedAt = &stageTs
	if updated.InboxEnteredAt == nil {
		t := existing.CreatedAt
		if t <= 0 {
			t = nowMs
		}
		updated.InboxEnteredAt = &t
	}
	updated.UpdatedAt = nowMs

	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, updated)
	}); err != nil {
		return nil, err
	}
	s.publish("note", updated.ID, "upsert")
	return s.buildNoteDetailWithLinks(ctx, ws, updated)
}

// TriageInboxItem graduates, archives, snoozes, promotes to Memory, or soft-deletes an Inbox memo.
func (s *Service) TriageInboxItem(ctx context.Context, idOrPrefix string, in TriageInboxInput) (*NoteDetail, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "move"
	}

	switch action {
	case "snooze":
		return s.SnoozeInboxItem(ctx, idOrPrefix, in.SnoozeDays)

	case "archive", "stale", "restore_active", "active":
		ws, existing, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
		if err != nil {
			return nil, err
		}
		if existing.FolderID == nil || *existing.FolderID != model.SysFolderInboxID {
			return nil, &BadRequestError{Message: "note is not in Inbox"}
		}
		nowMs := s.nowMs()
		updated := *existing
		if action == "archive" || action == "stale" {
			updated.InboxState = model.InboxStateStale
		} else {
			updated.InboxState = model.InboxStateActive
		}
		t := nowMs
		updated.InboxStageChangedAt = &t
		updated.UpdatedAt = nowMs
		if err := s.store.WithTx(ctx, func(tx db.Tx) error {
			return tx.UpsertNote(ctx, updated)
		}); err != nil {
			return nil, err
		}
		s.publish("note", updated.ID, "upsert")
		return s.buildNoteDetailWithLinks(ctx, ws, updated)

	case "trash", "delete":
		detail, err := s.GetNote(ctx, idOrPrefix)
		if err != nil {
			return nil, err
		}
		if _, err := s.DeleteNote(ctx, detail.ID, false); err != nil {
			return nil, err
		}
		return detail, nil

	case "promote_memory":
		detail, err := s.GetNote(ctx, idOrPrefix)
		if err != nil {
			return nil, err
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = strings.TrimSpace(detail.Title)
		}
		if title == "" {
			title = firstLineSummary(detail.PlainText, 72)
		}
		mem, err := s.Remember(ctx, RememberInput{
			Title:       title,
			Content:     detail.Markdown,
			Kind:        in.MemoryKind,
			Scope:       in.MemoryScope,
			Project:     in.MemoryProj,
			SourceAgent: "manual",
			Status:      "active",
			Tags:        MergeTagLists(detail.Tags, in.Tags),
		})
		if err != nil {
			return nil, err
		}
		_, _ = s.DeleteNote(ctx, detail.ID, false)
		return s.GetNote(ctx, mem.ID)

	case "move":
		upd := UpdateNoteInput{SetPlacement: true}
		if strings.TrimSpace(in.Title) != "" {
			t := strings.TrimSpace(in.Title)
			upd.Title = &t
		}
		if len(in.Tags) > 0 {
			upd.AddTags = in.Tags
		}
		if strings.TrimSpace(in.Collection) != "" {
			col, err := s.GetCollection(ctx, in.Collection)
			if err != nil {
				return nil, err
			}
			dbID := col.ID
			upd.HasDatabaseID = true
			upd.DatabaseID = &dbID
		} else if strings.TrimSpace(in.Folder) != "" {
			fRef := strings.TrimSpace(in.Folder)
			upd.HasFolderID = true
			upd.FolderID = &fRef
		} else {
			// Move to Workspace root (exiting Inbox).
			upd.HasFolderID = true
			upd.FolderID = nil
		}
		return s.UpdateNote(ctx, idOrPrefix, upd)

	default:
		return nil, &BadRequestError{Message: fmt.Sprintf("unsupported inbox triage action %q", in.Action)}
	}
}

// SweepInbox enforces the two-stage Inbox lifecycle policy (Active -> Stale -> Trash/Delete).
// Strictly idempotent and safe to run on startup, on an hourly timer, or on demand via CLI/MCP.
func (s *Service) SweepInbox(ctx context.Context, dryRun bool) (*InboxSweepResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	pol, err := s.GetInboxPolicy(ctx)
	if err != nil {
		return nil, err
	}
	res := &InboxSweepResult{
		DryRun:          dryRun,
		TransitionedIDs: []string{},
		TrashedIDs:      []string{},
		Policy:          pol,
	}
	if !pol.Enabled {
		return res, nil
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	const dayMs = int64(24 * time.Hour / time.Millisecond)

	var toStaleIDs []string
	var toDeleteIDs []string

	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID != nil || n.FolderID == nil || *n.FolderID != model.SysFolderInboxID {
			continue
		}
		if pol.ExemptFavorites && bool(n.Pinned) {
			res.SkippedExempt++
			continue
		}
		st := effectiveInboxState(n)
		stageAt := n.CreatedAt
		if n.InboxEnteredAt != nil && *n.InboxEnteredAt > 0 {
			stageAt = *n.InboxEnteredAt
		}
		if n.InboxStageChangedAt != nil && *n.InboxStageChangedAt > 0 {
			stageAt = *n.InboxStageChangedAt
		}
		elapsed := nowMs - stageAt

		if st == model.InboxStateActive && pol.StaleAfterDays > 0 && elapsed >= int64(pol.StaleAfterDays)*dayMs {
			res.TransitionedIDs = append(res.TransitionedIDs, n.ID)
			toStaleIDs = append(toStaleIDs, n.ID)
		} else if st == model.InboxStateStale && pol.AutoDeleteAfterDays > 0 && elapsed >= int64(pol.AutoDeleteAfterDays)*dayMs {
			res.TrashedIDs = append(res.TrashedIDs, n.ID)
			toDeleteIDs = append(toDeleteIDs, n.ID)
		}
	}

	if dryRun || (len(toStaleIDs) == 0 && len(toDeleteIDs) == 0) {
		return res, nil
	}

	if len(toStaleIDs) > 0 {
		fullByID, err := s.loadFullNotesByIDs(ctx, toStaleIDs)
		if err != nil {
			return nil, err
		}
		var updatedIDs []string
		if err := s.store.WithTx(ctx, func(tx db.Tx) error {
			for _, id := range toStaleIDs {
				n, ok := fullByID[id]
				if !ok {
					continue
				}
				n.InboxState = model.InboxStateStale
				t := nowMs
				n.InboxStageChangedAt = &t
				if n.InboxEnteredAt == nil {
					et := n.CreatedAt
					n.InboxEnteredAt = &et
				}
				n.UpdatedAt = nowMs
				if err := tx.UpsertNote(ctx, n); err != nil {
					return err
				}
				updatedIDs = append(updatedIDs, n.ID)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		for _, id := range updatedIDs {
			s.publish("note", id, "upsert")
		}
	}

	permanent := pol.DeleteMode == "permanent"
	for _, id := range toDeleteIDs {
		_, _ = s.DeleteNote(ctx, id, permanent)
	}

	return res, nil
}

// StartInboxSweeper runs an initial Inbox lifecycle sweep and repeats on interval until ctx is cancelled.
func (s *Service) StartInboxSweeper(ctx context.Context, interval time.Duration) {
	if s == nil {
		return
	}
	if interval <= 0 {
		interval = time.Hour
	}
	go func() {
		_, _ = s.SweepInbox(ctx, false)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = s.SweepInbox(ctx, false)
			}
		}
	}()
}

func firstLineSummary(text string, maxRunes int) string {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(strings.TrimLeft(line, "#-*•> "))
		if s == "" {
			continue
		}
		r := []rune(s)
		if len(r) > maxRunes {
			return string(r[:maxRunes]) + "…"
		}
		return s
	}
	return "Untitled"
}
