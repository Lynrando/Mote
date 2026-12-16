package noteops

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// LintFinding describes one deterministic workspace hygiene or link issue.
type LintFinding struct {
	ID          string `json:"id"`
	Category    string `json:"category"` // broken_link | broken_asset | unlinked_mention | orphan_note | empty_or_untitled | duplicate_title | tag_drift | heading_jump | open_comment_old | expiring_inbox | stale_memory
	Severity    string `json:"severity"` // error | warning | suggestion
	AutoFixable bool   `json:"auto_fixable"`
	NoteID      string `json:"note_id,omitempty"`
	NoteTitle   string `json:"note_title,omitempty"`
	TargetID    string `json:"target_id,omitempty"`
	TargetLabel string `json:"target_label,omitempty"`
	Message     string `json:"message"`
	DeepLink    string `json:"deep_link,omitempty"`
}

// LintSummary aggregates finding counts by severity and auto-fixability.
type LintSummary struct {
	Total       int `json:"total"`
	Errors      int `json:"errors"`
	Warnings    int `json:"warnings"`
	Suggestions int `json:"suggestions"`
	AutoFixable int `json:"auto_fixable"`
}

// LintReport is returned by LintWorkspace / mote lint / MCP lint_workspace.
type LintReport struct {
	Scope        string        `json:"scope"`
	ScannedNotes int           `json:"scanned_notes"`
	DurationMs   int64         `json:"duration_ms"`
	Summary      LintSummary   `json:"summary"`
	Findings     []LintFinding `json:"findings"`
}

// ApplyLintFixesInput selects deterministic safe auto-fixes to apply.
type ApplyLintFixesInput struct {
	Scope  string   `json:"scope,omitempty"`
	IDs    []string `json:"ids,omitempty"` // optional subset of LintFinding.ID values
	DryRun bool     `json:"dry_run,omitempty"`
}

// AppliedLintFix records one applied (or previewed) lint repair.
type AppliedLintFix struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Status   string `json:"status"` // fixed | would_fix | skipped | error
	Detail   string `json:"detail"`
}

// ApplyLintFixesResult summarizes batch lint repairs.
type ApplyLintFixesResult struct {
	DryRun  bool             `json:"dry_run"`
	Applied []AppliedLintFix `json:"applied"`
	Count   int              `json:"count"`
}

// LintWorkspace executes fast deterministic hygiene checks across the entire vault.
// Scope may be "all" (default), "links", "structure", "hygiene", "inbox", or "memory".
func (s *Service) LintWorkspace(ctx context.Context, scope string) (*LintReport, error) {
	start := time.Now()
	sc := strings.ToLower(strings.TrimSpace(scope))
	if sc == "" {
		sc = "all"
	}
	want := func(group string) bool {
		return sc == "all" || sc == group
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	blobs, _ := s.store.ListBlobs(ctx)
	blobSet := make(map[string]bool, len(blobs))
	for _, b := range blobs {
		blobSet[b.SHA256] = true
	}

	nowMs := s.nowMs()
	const dayMs = int64(24 * time.Hour / time.Millisecond)

	activeNotes := make([]model.Note, 0, len(ws.notes))
	activeNoteByID := make(map[string]model.Note, len(ws.notes))
	skillSubtree := ws.folderSubtreeSet(model.SysFolderSkillsID)

	for _, n := range ws.notes {
		if n.DeletedAt != nil || ws.isNoteEffectiveHidden(n) {
			continue
		}
		activeNotes = append(activeNotes, n)
		activeNoteByID[n.ID] = n
	}

	findings := make([]LintFinding, 0)
	addFinding := func(f LintFinding) {
		if f.NoteID != "" && f.DeepLink == "" {
			f.DeepLink = "mote://note/" + f.NoteID
		}
		findings = append(findings, f)
	}

	// Outlinks & backlinks maps for active notes.
	blCounts, _ := s.store.GetBacklinkCounts(ctx)
	outlinkCounts := make(map[string]int, len(activeNotes))

	// Duplicate title tracking (regular non-system notes).
	titlesMap := make(map[string][]model.Note)

	for _, n := range activeNotes {
		isInbox := n.DatabaseID == nil && n.FolderID != nil && *n.FolderID == model.SysFolderInboxID
		isSkill := n.DatabaseID == nil && n.FolderID != nil && skillSubtree[*n.FolderID]
		isMemory := n.DatabaseID != nil && *n.DatabaseID == model.SysCollectionMemoryID

		// 1. Links & broken assets.
		if want("links") || want("structure") {
			if len(n.ContentJSON) > 0 {
				if want("links") {
					links := tiptap.ExtractNoteLinks(n.ContentJSON)
					for _, l := range links {
						if l.TargetID != "" {
							if _, ok := activeNoteByID[l.TargetID]; ok {
								outlinkCounts[n.ID]++
								continue
							}
						}
						targetLbl := strings.TrimSpace(l.RawTarget)
						if targetLbl == "" {
							targetLbl = strings.TrimSpace(l.Label)
						}
						if targetLbl == "" {
							targetLbl = l.TargetID
						}
						addFinding(LintFinding{
							ID:          fmt.Sprintf("broken_link:%s:%s", n.ID, targetLbl),
							Category:    "broken_link",
							Severity:    "error",
							AutoFixable: false,
							NoteID:      n.ID,
							NoteTitle:   effectiveNoteTitle(n),
							TargetLabel: targetLbl,
							Message:     fmt.Sprintf("Broken wikilink [[%s]] points to a missing or deleted note", targetLbl),
						})
					}
				}

				if want("structure") {
					_, _, _, hashes := tiptap.ExtractProjection(n.ContentJSON)
					for _, h := range hashes {
						if !blobSet[h] {
							addFinding(LintFinding{
								ID:          fmt.Sprintf("broken_asset:%s:%s", n.ID, h[:min(12, len(h))]),
								Category:    "broken_asset",
								Severity:    "error",
								AutoFixable: false,
								NoteID:      n.ID,
								NoteTitle:   effectiveNoteTitle(n),
								TargetLabel: h,
								Message:     fmt.Sprintf("Embedded attachment mote-asset://%s is missing from local storage", h[:min(12, len(h))]),
							})
						}
					}

					if jump := detectHeadingJump(n.ContentJSON); jump != "" {
						addFinding(LintFinding{
							ID:          fmt.Sprintf("heading_jump:%s", n.ID),
							Category:    "heading_jump",
							Severity:    "suggestion",
							AutoFixable: false,
							NoteID:      n.ID,
							NoteTitle:   effectiveNoteTitle(n),
							Message:     jump,
						})
					}
				}
			}
		}

		// 2. Hygiene checks (untitled/empty, duplicate titles, orphans) — exclude Inbox/Skills/Memory where appropriate.
		if want("hygiene") && !isInbox && !isSkill && !isMemory {
			trimmedTitle := strings.TrimSpace(n.Title)
			trimmedPlain := strings.TrimSpace(n.PlainText)
			if trimmedTitle == "" {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("untitled:%s", n.ID),
					Category:    "empty_or_untitled",
					Severity:    "suggestion",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   "Untitled",
					Message:     "Note has no title",
				})
			} else {
				key := strings.ToLower(trimmedTitle)
				titlesMap[key] = append(titlesMap[key], n)
			}
			if len([]rune(trimmedPlain)) < 10 && n.DatabaseID == nil {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("empty_body:%s", n.ID),
					Category:    "empty_or_untitled",
					Severity:    "suggestion",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   effectiveNoteTitle(n),
					Message:     "Note body is empty or very short (<10 chars)",
				})
			}
			tags := ws.noteTagLabels(n.ID)
			if blCounts[n.ID] == 0 && outlinkCounts[n.ID] == 0 && len(tags) == 0 && n.DatabaseID == nil {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("orphan:%s", n.ID),
					Category:    "orphan_note",
					Severity:    "suggestion",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   effectiveNoteTitle(n),
					Message:     "Orphan note with zero links and zero tags",
				})
			}
		}

		// 3. Expiring Inbox items.
		if want("inbox") && isInbox {
			if effectiveInboxState(n) == model.InboxStateStale {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("expiring_inbox:%s", n.ID),
					Category:    "expiring_inbox",
					Severity:    "warning",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   effectiveNoteTitle(n),
					Message:     "Stale Inbox memo awaiting triage before auto-trash",
				})
			}
		}

		// 4. Stale or unreviewed Memories.
		if want("memory") && isMemory {
			statusVal := memoryPropString(ws, n.ID, model.SysMemoryPropStatusID)
			if statusVal == "needs_review" {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("memory_review:%s", n.ID),
					Category:    "stale_memory",
					Severity:    "warning",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   effectiveNoteTitle(n),
					Message:     "Memory entry is marked 'Needs Review'",
				})
			} else if statusVal == "" || statusVal == "active" {
				if (nowMs - n.UpdatedAt) > 90*dayMs {
					addFinding(LintFinding{
						ID:          fmt.Sprintf("memory_stale:%s", n.ID),
						Category:    "stale_memory",
						Severity:    "suggestion",
						AutoFixable: false,
						NoteID:      n.ID,
						NoteTitle:   effectiveNoteTitle(n),
						Message:     "Active memory has not been verified in over 90 days",
					})
				}
			}
		}
	}

	// Duplicate titles.
	if want("hygiene") {
		for _, dupes := range titlesMap {
			if len(dupes) < 2 {
				continue
			}
			for _, n := range dupes {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("duplicate_title:%s", n.ID),
					Category:    "duplicate_title",
					Severity:    "warning",
					AutoFixable: false,
					NoteID:      n.ID,
					NoteTitle:   n.Title,
					Message:     fmt.Sprintf("Duplicate note title %q (%d notes share this title)", n.Title, len(dupes)),
				})
			}
		}

		// Tag drift (punctuation/separator/case variants, e.g. "k8s" vs "K8s" or "ai-agent" vs "ai_agent").
		tags, _ := s.ListTags(ctx)
		canonMap := make(map[string][]TagInfo)
		for _, t := range tags {
			canon := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(t.Label))
			if canon != "" {
				canonMap[canon] = append(canonMap[canon], t)
			}
		}
		for _, group := range canonMap {
			if len(group) < 2 {
				continue
			}
			// Keep highest-count tag as canonical target.
			best := group[0]
			for _, g := range group[1:] {
				if g.Count > best.Count {
					best = g
				}
			}
			for _, g := range group {
				if g.Label == best.Label {
					continue
				}
				addFinding(LintFinding{
					ID:          fmt.Sprintf("tag_drift:%s->%s", g.Label, best.Label),
					Category:    "tag_drift",
					Severity:    "warning",
					AutoFixable: true,
					NoteTitle:   "#" + g.Label,
					TargetLabel: best.Label,
					Message:     fmt.Sprintf("Tag #%s (%d) appears to duplicate #%s (%d)", g.Label, g.Count, best.Label, best.Count),
				})
			}
		}
	}

	// Unlinked mentions (cap scan to top 60 titled notes to stay sub-50ms).
	if want("links") {
		scannedTargets := 0
		for _, n := range activeNotes {
			if scannedTargets >= 60 {
				break
			}
			if n.DatabaseID != nil || (n.FolderID != nil && (*n.FolderID == model.SysFolderInboxID || skillSubtree[*n.FolderID])) {
				continue
			}
			if len([]rune(strings.TrimSpace(n.Title))) < 4 {
				continue
			}
			scannedTargets++
			mentions, mErr := s.GetUnlinkedMentions(ctx, n.ID)
			if mErr != nil {
				continue
			}
			for _, m := range mentions {
				addFinding(LintFinding{
					ID:          fmt.Sprintf("unlinked_mention:%s->%s", m.SourceNoteID, n.ID),
					Category:    "unlinked_mention",
					Severity:    "warning",
					AutoFixable: true,
					NoteID:      m.SourceNoteID,
					NoteTitle:   m.SourceTitle,
					TargetID:    n.ID,
					TargetLabel: n.Title,
					Message:     fmt.Sprintf("Mentions %q (%dx) without a [[wikilink]]", n.Title, m.Count),
				})
			}
		}
	}

	// Old unresolved comments (>14 days).
	if want("structure") {
		if threads, tErr := s.store.ListCommentThreads(ctx, false); tErr == nil {
			for _, th := range threads {
				if th.ResolvedAt != nil || th.DeletedAt != nil {
					continue
				}
				if (nowMs - th.CreatedAt) > 14*dayMs {
					nt := activeNoteByID[th.NoteID]
					if nt.ID == "" {
						continue
					}
					addFinding(LintFinding{
						ID:          fmt.Sprintf("open_comment:%s", th.ID),
						Category:    "open_comment_old",
						Severity:    "suggestion",
						AutoFixable: false,
						NoteID:      th.NoteID,
						NoteTitle:   effectiveNoteTitle(nt),
						Message:     "Unresolved comment thread older than 14 days",
					})
				}
			}
		}
	}

	summary := LintSummary{Total: len(findings)}
	for _, f := range findings {
		switch f.Severity {
		case "error":
			summary.Errors++
		case "warning":
			summary.Warnings++
		default:
			summary.Suggestions++
		}
		if f.AutoFixable {
			summary.AutoFixable++
		}
	}

	return &LintReport{
		Scope:        sc,
		ScannedNotes: len(activeNotes),
		DurationMs:   time.Since(start).Milliseconds(),
		Summary:      summary,
		Findings:     findings,
	}, nil
}

// ApplyLintFixes runs deterministic safe auto-repairs (linking unlinked mentions and normalizing drifted tags).
func (s *Service) ApplyLintFixes(ctx context.Context, in ApplyLintFixesInput) (*ApplyLintFixesResult, error) {
	report, err := s.LintWorkspace(ctx, in.Scope)
	if err != nil {
		return nil, err
	}
	idFilter := make(map[string]bool, len(in.IDs))
	for _, id := range in.IDs {
		if s := strings.TrimSpace(id); s != "" {
			idFilter[s] = true
		}
	}

	out := &ApplyLintFixesResult{
		DryRun:  in.DryRun,
		Applied: []AppliedLintFix{},
	}

	for _, f := range report.Findings {
		if !f.AutoFixable {
			continue
		}
		if len(idFilter) > 0 && !idFilter[f.ID] {
			continue
		}
		switch f.Category {
		case "unlinked_mention":
			if in.DryRun {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "would_fix",
					Detail:   fmt.Sprintf("Link mention of [[%s]] inside %q", f.TargetLabel, f.NoteTitle),
				})
				out.Count++
				continue
			}
			if _, _, err := s.LinkUnlinkedMention(ctx, f.NoteID, f.TargetID); err != nil {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "error",
					Detail:   err.Error(),
				})
			} else {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "fixed",
					Detail:   fmt.Sprintf("Linked [[%s]] inside %q", f.TargetLabel, f.NoteTitle),
				})
				out.Count++
			}

		case "tag_drift":
			oldLabel := strings.TrimPrefix(f.NoteTitle, "#")
			newLabel := f.TargetLabel
			if in.DryRun {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "would_fix",
					Detail:   fmt.Sprintf("Merge tag #%s into #%s", oldLabel, newLabel),
				})
				out.Count++
				continue
			}
			if _, err := s.RenameTag(ctx, oldLabel, newLabel); err != nil {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "error",
					Detail:   err.Error(),
				})
			} else {
				out.Applied = append(out.Applied, AppliedLintFix{
					ID:       f.ID,
					Category: f.Category,
					Status:   "fixed",
					Detail:   fmt.Sprintf("Merged #%s into #%s", oldLabel, newLabel),
				})
				out.Count++
			}
		}
	}
	return out, nil
}

func detectHeadingJump(contentJSON json.RawMessage) string {
	var doc struct {
		Content []struct {
			Type  string         `json:"type"`
			Attrs map[string]any `json:"attrs"`
		} `json:"content"`
	}
	if err := json.Unmarshal(contentJSON, &doc); err != nil {
		return ""
	}
	prev := 0
	for _, blk := range doc.Content {
		if blk.Type != "heading" {
			continue
		}
		lvlFloat, _ := blk.Attrs["level"].(float64)
		lvl := int(lvlFloat)
		if lvl <= 0 {
			continue
		}
		if prev > 0 && lvl > prev+1 {
			return fmt.Sprintf("Heading hierarchy skips from H%d directly to H%d", prev, lvl)
		}
		prev = lvl
	}
	return ""
}
