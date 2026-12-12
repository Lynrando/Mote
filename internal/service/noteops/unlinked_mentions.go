package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

type unlinkedMentionsSQLStore interface {
	GetUnlinkedMentions(ctx context.Context, noteID string, hiddenFilter string) ([]model.UnlinkedMention, error)
}

// UnlinkedMentionsResult wraps the unlinked mentions pointing conceptually to a target note.
type UnlinkedMentionsResult struct {
	NoteID           string                  `json:"note_id"`
	Title            string                  `json:"title"`
	UnlinkedMentions []model.UnlinkedMention `json:"unlinked_mentions"`
}

// LinkMentionResult summarizes an executed LinkUnlinkedMention mutation.
type LinkMentionResult struct {
	Note         *model.Note `json:"note"`
	SourceNoteID string      `json:"source_note_id"`
	TargetNoteID string      `json:"target_note_id"`
	LinkedCount  int         `json:"linked_count"`
}

// GetUnlinkedMentions finds active non-deleted notes (not already linking to noteRef in note_links)
// whose plain text mentions noteRef's trimmed Title (minimum 2 runes), respecting optional VisibilityFilter.
func (s *Service) GetUnlinkedMentions(ctx context.Context, noteRef string, vis ...VisibilityFilter) ([]model.UnlinkedMention, error) {
	filter := VisibilityAll
	if len(vis) > 0 && vis[0] != "" {
		filter = vis[0]
	}
	res, err := s.GetUnlinkedMentionsResult(ctx, noteRef, filter)
	if err != nil {
		return nil, err
	}
	return res.UnlinkedMentions, nil
}

// GetUnlinkedMentionsResult resolves noteRef (by UUID, short prefix, or title) and returns
// its metadata plus all matching UnlinkedMention items filtered by vis.
func (s *Service) GetUnlinkedMentionsResult(ctx context.Context, noteRef string, vis VisibilityFilter) (*UnlinkedMentionsResult, error) {
	trimmed := strings.TrimSpace(noteRef)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	if vis == "" {
		vis = VisibilityAll
	}

	// Fast path when s.store implements unlinkedMentionsSQLStore and trimmed is an exact note ID.
	if sqlUM, ok := s.store.(unlinkedMentionsSQLStore); ok {
		note, err := s.store.GetNote(ctx, trimmed)
		if err != nil {
			return nil, err
		}
		if note != nil {
			mentions, mErr := sqlUM.GetUnlinkedMentions(ctx, note.ID, string(vis))
			if mErr != nil {
				if errors.Is(mErr, db.ErrNotFound) {
					return nil, fmt.Errorf("%w: note %q", ErrNotFound, noteRef)
				}
				return nil, mErr
			}
			if mentions == nil {
				mentions = []model.UnlinkedMention{}
			}
			return &UnlinkedMentionsResult{
				NoteID:           note.ID,
				Title:            strings.TrimSpace(note.Title),
				UnlinkedMentions: mentions,
			}, nil
		}
	}

	// Fallback / short-prefix or title resolution.
	ws, target, err := s.loadMetadataAndFullNoteOrTitle(ctx, trimmed)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(target.Title)
	if utf8.RuneCountInString(title) < 2 {
		return &UnlinkedMentionsResult{
			NoteID:           target.ID,
			Title:            title,
			UnlinkedMentions: []model.UnlinkedMention{},
		}, nil
	}

	if sqlUM, ok := s.store.(unlinkedMentionsSQLStore); ok {
		mentions, mErr := sqlUM.GetUnlinkedMentions(ctx, target.ID, string(vis))
		if mErr != nil {
			return nil, mErr
		}
		if mentions == nil {
			mentions = []model.UnlinkedMention{}
		}
		return &UnlinkedMentionsResult{
			NoteID:           target.ID,
			Title:            title,
			UnlinkedMentions: mentions,
		}, nil
	}

	// Pure-Go generic db.Store fallback.
	backlinks, err := s.store.ListBacklinks(ctx, target.ID)
	if err != nil {
		return nil, err
	}
	alreadyLinked := make(map[string]struct{}, len(backlinks))
	for _, bl := range backlinks {
		alreadyLinked[bl.SourceNoteID] = struct{}{}
	}

	allNotes, err := s.store.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	mentions := make([]model.UnlinkedMention, 0)
	for _, n := range allNotes {
		if n.DeletedAt != nil || n.ID == target.ID {
			continue
		}
		if _, linked := alreadyLinked[n.ID]; linked {
			continue
		}
		if !vis.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		cnt, matchedText, snippet := db.FindUnlinkedTitleMatches(n.PlainText, title)
		if cnt == 0 {
			continue
		}
		mentions = append(mentions, model.UnlinkedMention{
			SourceNoteID: n.ID,
			SourceTitle:  n.Title,
			MatchedText:  matchedText,
			Context:      snippet,
			Count:        cnt,
			UpdatedAt:    n.UpdatedAt,
		})
	}
	sort.Slice(mentions, func(i, j int) bool {
		if mentions[i].UpdatedAt != mentions[j].UpdatedAt {
			return mentions[i].UpdatedAt > mentions[j].UpdatedAt
		}
		return mentions[i].SourceNoteID > mentions[j].SourceNoteID
	})
	return &UnlinkedMentionsResult{
		NoteID:           target.ID,
		Title:            title,
		UnlinkedMentions: mentions,
	}, nil
}

// LinkUnlinkedMention walks sourceNote.ContentJSON ProseMirror tree (skipping codeBlock nodes,
// text nodes carrying code or link marks, and existing noteLink nodes), splits matching plain-text
// occurrences of targetNote.Title into [beforeText, noteLink, afterText], records a revision snapshot,
// updates note_links, broadcasts SSE change, and returns the updated source *model.Note and linked count.
func (s *Service) LinkUnlinkedMention(ctx context.Context, sourceNoteID, targetNoteID string) (*model.Note, int, error) {
	srcRef := strings.TrimSpace(sourceNoteID)
	dstRef := strings.TrimSpace(targetNoteID)
	if srcRef == "" || dstRef == "" {
		return nil, 0, &BadRequestError{Message: "both source_note_id and target_note_id are required"}
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, 0, err
	}
	srcMeta, err := ws.resolveNoteRefOrTitle(srcRef)
	if err != nil {
		return nil, 0, err
	}
	dstMeta, err := ws.resolveNoteRefOrTitle(dstRef)
	if err != nil {
		return nil, 0, err
	}
	if srcMeta.ID == dstMeta.ID {
		return nil, 0, &BadRequestError{
			Code:    "self_link",
			Message: "cannot link a note mention to itself",
		}
	}

	source, err := s.store.GetNote(ctx, srcMeta.ID)
	if err != nil {
		return nil, 0, err
	}
	if source == nil || source.DeletedAt != nil {
		return nil, 0, fmt.Errorf("%w: source note %q", ErrNotFound, sourceNoteID)
	}
	target, err := s.store.GetNote(ctx, dstMeta.ID)
	if err != nil {
		return nil, 0, err
	}
	if target == nil || target.DeletedAt != nil {
		return nil, 0, fmt.Errorf("%w: target note %q", ErrNotFound, targetNoteID)
	}

	targetTitle := strings.TrimSpace(target.Title)
	if utf8.RuneCountInString(targetTitle) < 2 {
		cp := *source
		return &cp, 0, nil
	}

	normDoc, err := tiptap.NormalizeDocJSON(source.ContentJSON)
	if err != nil {
		return nil, 0, &BadRequestError{Message: "invalid source content_json: " + err.Error()}
	}
	var root map[string]any
	if err := json.Unmarshal(normDoc, &root); err != nil {
		return nil, 0, &BadRequestError{Message: "decode source content_json: " + err.Error()}
	}

	linkedCount := linkMentionsInPMNode(root, target.ID, targetTitle)
	if linkedCount == 0 {
		cp := *source
		return &cp, 0, nil
	}

	patchedBytes, err := json.Marshal(root)
	if err != nil {
		return nil, 0, err
	}

	nowMs := max(source.UpdatedAt+1, s.nowMs())
	resolvedDoc, dbLinks, _, _, hasUnresolved, err := ws.resolveAndBuildNoteLinksWithFlag(
		source.ID, source.FolderID, source.DatabaseID, patchedBytes, nowMs,
	)
	if err != nil {
		return nil, 0, &BadRequestError{Message: err.Error()}
	}
	plainText, excerpt, coverHash, _ := tiptap.ExtractProjection(resolvedDoc)

	updated := *source
	updated.ContentJSON = json.RawMessage(bytes.Clone(resolvedDoc))
	updated.PlainText = plainText
	updated.Excerpt = excerpt
	updated.CoverBlobHash = coverHash
	updated.UpdatedAt = nowMs

	var commentRec commentReconcileResult
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if _, recErr := s.recordRevisionTx(ctx, tx, *source, "auto", nowMs); recErr != nil {
			return recErr
		}
		if err := upsertNoteWithKnownLinkFlag(ctx, tx, updated, hasUnresolved); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, updated.ID, dbLinks); err != nil {
			return err
		}
		rec, recErr := reconcileDocumentCommentsTx(ctx, tx, updated.ID, source.ContentJSON, updated.ContentJSON, nowMs)
		if recErr != nil {
			return recErr
		}
		commentRec = rec
		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	s.publish("note", updated.ID, "upsert")
	if commentRec.changed() {
		s.publish("comment", updated.ID, commentRec.eventAction())
	}
	return &updated, linkedCount, nil
}

func isSkippedMentionNodeType(nodeType string) bool {
	switch nodeType {
	case "codeBlock", "noteLink", "htmlBlock", "blockMath", "inlineMath",
		"moteImage", "moteAttachment", "moteWhiteboard", "moteCollection",
		"horizontalRule", "hardBreak":
		return true
	default:
		return false
	}
}

func textNodeHasCodeOrLinkMark(node map[string]any) bool {
	rawMarks, ok := node["marks"].([]any)
	if !ok || len(rawMarks) == 0 {
		return false
	}
	for _, rm := range rawMarks {
		m, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		mt, _ := m["type"].(string)
		if mt == "code" || mt == "link" {
			return true
		}
	}
	return false
}

func inlineBoundaryEdgeRunes(node map[string]any) (first rune, last rune) {
	if node == nil {
		return 0, 0
	}
	nt, _ := node["type"].(string)
	var s string
	switch nt {
	case "text":
		s, _ = node["text"].(string)
	case "noteLink":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			s, _ = attrs["label"].(string)
			if s == "" {
				s, _ = attrs["rawTarget"].(string)
			}
		}
	case "inlineMath":
		if attrs, ok := node["attrs"].(map[string]any); ok {
			s, _ = attrs["latex"].(string)
		}
	}
	if s == "" {
		return 0, 0
	}
	first, _ = utf8.DecodeRuneInString(s)
	last, _ = utf8.DecodeLastRuneInString(s)
	return first, last
}

func linkMentionsInPMNode(node map[string]any, targetID, targetTitle string) int {
	if node == nil {
		return 0
	}
	nodeType, _ := node["type"].(string)
	if isSkippedMentionNodeType(nodeType) {
		return 0
	}
	children, ok := node["content"].([]any)
	if !ok || len(children) == 0 {
		return 0
	}

	totalLinked := 0
	newChildren := make([]any, 0, len(children))
	mutatedHere := false

	for i, rawChild := range children {
		childMap, ok := rawChild.(map[string]any)
		if !ok || childMap == nil {
			newChildren = append(newChildren, rawChild)
			continue
		}
		childType, _ := childMap["type"].(string)
		if childType != "text" {
			totalLinked += linkMentionsInPMNode(childMap, targetID, targetTitle)
			newChildren = append(newChildren, childMap)
			continue
		}

		if textNodeHasCodeOrLinkMark(childMap) {
			newChildren = append(newChildren, childMap)
			continue
		}

		rawText, _ := childMap["text"].(string)
		if rawText == "" {
			newChildren = append(newChildren, childMap)
			continue
		}

		var prevAdj, nextAdj rune
		if i > 0 {
			if prevMap, ok := children[i-1].(map[string]any); ok {
				_, prevAdj = inlineBoundaryEdgeRunes(prevMap)
			}
		}
		if i+1 < len(children) {
			if nextMap, ok := children[i+1].(map[string]any); ok {
				nextAdj, _ = inlineBoundaryEdgeRunes(nextMap)
			}
		}

		textRunes := []rune(rawText)
		spans := db.FindTitleMentionSpans(textRunes, targetTitle, prevAdj, nextAdj)
		if len(spans) == 0 {
			newChildren = append(newChildren, childMap)
			continue
		}

		mutatedHere = true
		totalLinked += len(spans)
		rawMarks, hasMarks := childMap["marks"]

		makeTextSpan := func(seg string) map[string]any {
			tn := map[string]any{
				"type": "text",
				"text": seg,
			}
			if hasMarks && rawMarks != nil {
				tn["marks"] = cloneMarksSlice(rawMarks)
			}
			return tn
		}

		cursor := 0
		for _, sp := range spans {
			if sp.StartRune > cursor {
				newChildren = append(newChildren, makeTextSpan(string(textRunes[cursor:sp.StartRune])))
			}
			newChildren = append(newChildren, map[string]any{
				"type": "noteLink",
				"attrs": map[string]any{
					"id":       targetID,
					"targetId": targetID,
					"label":    targetTitle,
					"heading":  "",
					"trigger":  "wikilink",
				},
			})
			cursor = sp.EndRune
		}
		if cursor < len(textRunes) {
			newChildren = append(newChildren, makeTextSpan(string(textRunes[cursor:])))
		}
	}

	if mutatedHere {
		node["content"] = newChildren
	}
	return totalLinked
}

func cloneMarksSlice(raw any) any {
	arr, ok := raw.([]any)
	if !ok {
		return raw
	}
	out := make([]any, len(arr))
	for i, item := range arr {
		if m, ok := item.(map[string]any); ok {
			cp := make(map[string]any, len(m))
			for k, v := range m {
				cp[k] = v
			}
			out[i] = cp
		} else {
			out[i] = item
		}
	}
	return out
}
