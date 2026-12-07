package noteops

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// CreateCommentInput configures creation of a new comment thread (page, block, or inline selection).
type CreateCommentInput struct {
	ID        string `json:"id,omitempty"`
	NoteID    string `json:"note_id,omitempty"`
	Body      string `json:"body"`
	Author    string `json:"author,omitempty"`
	Scope     string `json:"scope,omitempty"`
	BlockID   string `json:"block_id,omitempty"`
	Quote     string `json:"quote,omitempty"`
	QuoteText string `json:"quote_text,omitempty"`
}

// DeleteCommentResult reports the outcome of deleting a comment message or thread.
type DeleteCommentResult struct {
	Deleted       bool                 `json:"deleted"`
	ID            string               `json:"id"`
	ThreadID      string               `json:"thread_id"`
	NoteID        string               `json:"note_id"`
	ThreadDeleted bool                 `json:"thread_deleted"`
	Thread        *model.CommentThread `json:"thread,omitempty"`
}

func (ws *workspaceSnapshot) resolveCommentNoteRef(noteRef string) (*model.Note, error) {
	trimmed := strings.TrimSpace(noteRef)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note reference is required"}
	}
	// 1. Exact UUID match first.
	for _, n := range ws.notes {
		if n.ID == trimmed {
			if n.DeletedAt != nil {
				return nil, fmt.Errorf("%w: note %q is in trash", ErrNotFound, noteRef)
			}
			cp := n
			return &cp, nil
		}
	}
	// 2. Exact case-insensitive Title match across active notes/records.
	var titleMatches []model.Note
	for _, n := range ws.notes {
		if n.DeletedAt == nil && strings.EqualFold(strings.TrimSpace(n.Title), trimmed) {
			titleMatches = append(titleMatches, n)
		}
	}
	if len(titleMatches) == 1 {
		cp := titleMatches[0]
		return &cp, nil
	}
	if len(titleMatches) > 1 {
		ids := make([]string, 0, min(len(titleMatches), 5))
		for i := 0; i < len(titleMatches) && i < 5; i++ {
			ids = append(ids, ws.uniqueShortID(titleMatches[i].ID))
		}
		return nil, fmt.Errorf("%w: note title %q matched %d notes (%s)", ErrAmbiguousID, noteRef, len(titleMatches), strings.Join(ids, ", "))
	}
	// 3. Unique UUID prefix match.
	note, err := ws.resolveNoteRef(trimmed)
	if err != nil {
		return nil, err
	}
	if note.DeletedAt != nil {
		return nil, fmt.Errorf("%w: note %q is in trash", ErrNotFound, noteRef)
	}
	return note, nil
}

func resolveCommentThreadRef(threads []model.CommentThread, ref string) (*model.CommentThread, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "comment thread id is required"}
	}
	lower := strings.ToLower(trimmed)
	var matches []model.CommentThread
	for _, th := range threads {
		if th.DeletedAt != nil {
			continue
		}
		if th.ID == trimmed {
			cp := th
			return &cp, nil
		}
		if strings.HasPrefix(strings.ToLower(th.ID), lower) {
			matches = append(matches, th)
		}
	}
	if len(matches) == 1 {
		cp := matches[0]
		return &cp, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%w: comment thread prefix %q matched %d threads", ErrAmbiguousID, ref, len(matches))
	}
	return nil, fmt.Errorf("%w: comment thread %q", ErrNotFound, ref)
}

func resolveCommentMessageRef(msgs []model.CommentMessage, ref string) (*model.CommentMessage, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "comment message id is required"}
	}
	lower := strings.ToLower(trimmed)
	var matches []model.CommentMessage
	for _, m := range msgs {
		if m.DeletedAt != nil {
			continue
		}
		if m.ID == trimmed {
			cp := m
			return &cp, nil
		}
		if strings.HasPrefix(strings.ToLower(m.ID), lower) {
			matches = append(matches, m)
		}
	}
	if len(matches) == 1 {
		cp := matches[0]
		return &cp, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%w: comment message prefix %q matched %d messages", ErrAmbiguousID, ref, len(matches))
	}
	return nil, fmt.Errorf("%w: comment message %q", ErrNotFound, ref)
}

func uniquePrefixForID(id string, allIDs []string) string {
	for _, length := range []int{8, 18, 23, len(id)} {
		if length >= len(id) {
			return id
		}
		prefix := strings.ToLower(id[:length])
		matches := 0
		for _, other := range allIDs {
			if strings.HasPrefix(strings.ToLower(other), prefix) {
				matches++
				if matches > 1 {
					break
				}
			}
		}
		if matches <= 1 {
			return id[:length]
		}
	}
	return id
}

func (s *Service) enrichCommentShortIDs(ctx context.Context, threads []model.CommentThread) {
	if len(threads) == 0 {
		return
	}
	allThreads, _ := s.store.ListCommentThreads(ctx, false)
	allMsgs, _ := s.store.ListCommentMessages(ctx, false)

	threadIDs := make([]string, 0, max(len(allThreads), len(threads)))
	for _, t := range allThreads {
		if t.DeletedAt == nil {
			threadIDs = append(threadIDs, t.ID)
		}
	}
	msgIDs := make([]string, 0, len(allMsgs))
	for _, m := range allMsgs {
		if m.DeletedAt == nil {
			msgIDs = append(msgIDs, m.ID)
		}
	}

	combinedIDs := make([]string, 0, len(threadIDs)+len(msgIDs))
	combinedIDs = append(combinedIDs, threadIDs...)
	combinedIDs = append(combinedIDs, msgIDs...)

	for i := range threads {
		threads[i].ShortID = uniquePrefixForID(threads[i].ID, combinedIDs)
		for j := range threads[i].Messages {
			threads[i].Messages[j].ShortID = uniquePrefixForID(threads[i].Messages[j].ID, combinedIDs)
		}
	}
}

func (s *Service) enrichSingleThreadShortIDs(ctx context.Context, th *model.CommentThread) *model.CommentThread {
	if th == nil {
		return nil
	}
	slice := []model.CommentThread{*th}
	s.enrichCommentShortIDs(ctx, slice)
	out := slice[0]
	return &out
}

// ListOpenCommentCounts returns a map of note_id -> open comment thread count across active notes.
func (s *Service) ListOpenCommentCounts(ctx context.Context) (map[string]int, error) {
	counts, err := s.store.ListAllOpenCommentCounts(ctx)
	if err != nil {
		return nil, err
	}
	if counts == nil {
		counts = map[string]int{}
	}
	return counts, nil
}

// ListComments lists comment threads for noteRef filtered by status ("open" | "resolved" | "all", default "all").
func (s *Service) ListComments(ctx context.Context, noteRef string, status string) ([]model.CommentThread, error) {
	normStatus := strings.ToLower(strings.TrimSpace(status))
	if normStatus == "" {
		normStatus = "all"
	}
	switch normStatus {
	case "open", "resolved", "all":
	default:
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid comment status %q (expected open, resolved, or all)", status)}
	}

	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveCommentNoteRef(noteRef)
	if err != nil {
		return nil, err
	}

	allThreads, err := s.store.ListCommentThreadsByNote(ctx, note.ID, false)
	if err != nil {
		return nil, err
	}
	out := make([]model.CommentThread, 0, len(allThreads))
	for _, th := range allThreads {
		if th.DeletedAt != nil {
			continue
		}
		switch normStatus {
		case "open":
			if th.ResolvedAt != nil {
				continue
			}
		case "resolved":
			if th.ResolvedAt == nil {
				continue
			}
		}
		if th.Messages == nil {
			th.Messages = []model.CommentMessage{}
		}
		out = append(out, th)
	}
	s.enrichCommentShortIDs(ctx, out)
	return out, nil
}

// GetCommentThread returns a single comment thread (with ordered active messages) by UUID or unique short prefix.
func (s *Service) GetCommentThread(ctx context.Context, threadRef string) (*model.CommentThread, error) {
	threads, err := s.store.ListCommentThreads(ctx, false)
	if err != nil {
		return nil, err
	}
	found, err := resolveCommentThreadRef(threads, threadRef)
	if err != nil {
		return nil, err
	}
	return s.enrichSingleThreadShortIDs(ctx, found), nil
}

// CreateCommentThread creates a page, block, or inline comment thread and, when Quote is non-empty
// and not yet marked in the note's ProseMirror content_json, automatically anchors a ProseMirror
// `comment` mark (`{"type":"comment","attrs":{"threadId":thread.ID}}`) onto the first matching text range.
func (s *Service) CreateCommentThread(ctx context.Context, in CreateCommentInput) (*model.CommentThread, error) {
	body := strings.TrimSpace(in.Body)
	if body == "" {
		return nil, &BadRequestError{Message: "comment body is required"}
	}
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	note, err := ws.resolveCommentNoteRef(in.NoteID)
	if err != nil {
		return nil, err
	}

	quote := in.Quote
	if quote == "" {
		quote = in.QuoteText
	}
	if strings.TrimSpace(quote) == "" {
		quote = ""
	}
	blockID := strings.TrimSpace(in.BlockID)

	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		switch {
		case quote != "":
			scope = model.CommentScopeInline
		case blockID != "":
			scope = model.CommentScopeBlock
		default:
			scope = model.CommentScopePage
		}
	}
	switch scope {
	case model.CommentScopePage, model.CommentScopeInline, model.CommentScopeBlock:
	default:
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid comment scope %q (expected page, inline, or block)", in.Scope)}
	}

	author := strings.TrimSpace(in.Author)
	if author == "" {
		author = "You"
	}

	threadID := strings.TrimSpace(in.ID)
	if threadID == "" {
		threadID = model.NewUUIDv7()
	}
	msgID := model.NewUUIDv7()
	nowMs := s.nowMs()

	var (
		created     *model.CommentThread
		noteMutated bool
	)

	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		curNote, err := tx.GetNote(ctx, note.ID)
		if err != nil {
			return err
		}
		if curNote == nil || curNote.DeletedAt != nil {
			return fmt.Errorf("%w: note %q", ErrNotFound, note.ID)
		}

		if quote != "" {
			normBytes, normErr := tiptap.NormalizeDocJSON(curNote.ContentJSON)
			if normErr == nil {
				var doc map[string]any
				if json.Unmarshal(normBytes, &doc) == nil && !docHasCommentMark(doc, threadID) {
					anchored := anchorQuoteInProseMirrorDoc(doc, quote, threadID)
					if !anchored && strings.TrimSpace(quote) != quote {
						anchored = anchorQuoteInProseMirrorDoc(doc, strings.TrimSpace(quote), threadID)
					}
					if anchored {
						updatedRaw, mErr := json.Marshal(doc)
						if mErr == nil {
							plain, excerpt, cover, _ := tiptap.ExtractProjection(updatedRaw)
							curNote.ContentJSON = json.RawMessage(updatedRaw)
							curNote.PlainText = plain
							curNote.Excerpt = excerpt
							curNote.CoverBlobHash = cover
							curNote.UpdatedAt = nowMs
							if err := tx.UpsertNote(ctx, *curNote); err != nil {
								return err
							}
							noteMutated = true
						}
					}
				}
			}
		}

		th := model.CommentThread{
			ID:        threadID,
			NoteID:    curNote.ID,
			Scope:     scope,
			BlockID:   blockID,
			QuoteText: quote,
			CreatedAt: nowMs,
			UpdatedAt: nowMs,
		}
		if err := tx.UpsertCommentThread(ctx, th); err != nil {
			return err
		}
		msg := model.CommentMessage{
			ID:        msgID,
			ThreadID:  threadID,
			Author:    author,
			Body:      body,
			CreatedAt: nowMs,
			UpdatedAt: nowMs,
		}
		if err := tx.UpsertCommentMessage(ctx, msg); err != nil {
			return err
		}
		loaded, err := tx.GetCommentThread(ctx, threadID)
		if err != nil {
			return err
		}
		created = loaded
		return nil
	}); err != nil {
		return nil, err
	}

	if noteMutated {
		s.publish("note", note.ID, "upsert")
	}
	s.publish("comment", note.ID, "upsert")
	return s.enrichSingleThreadShortIDs(ctx, created), nil
}

// ReplyCommentThread appends a reply message to an existing comment thread.
func (s *Service) ReplyCommentThread(ctx context.Context, threadRef string, author, body string) (*model.CommentThread, error) {
	cleanBody := strings.TrimSpace(body)
	if cleanBody == "" {
		return nil, &BadRequestError{Message: "reply body is required"}
	}
	cleanAuthor := strings.TrimSpace(author)
	if cleanAuthor == "" {
		cleanAuthor = "You"
	}

	threads, err := s.store.ListCommentThreads(ctx, false)
	if err != nil {
		return nil, err
	}
	target, err := resolveCommentThreadRef(threads, threadRef)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	msgID := model.NewUUIDv7()
	var updated *model.CommentThread

	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		cur, err := tx.GetCommentThread(ctx, target.ID)
		if err != nil {
			return err
		}
		if cur == nil || cur.DeletedAt != nil {
			return fmt.Errorf("%w: comment thread %q", ErrNotFound, target.ID)
		}
		msgAt := nowMs
		for _, existing := range cur.Messages {
			if existing.CreatedAt >= msgAt {
				msgAt = existing.CreatedAt + 1
			}
		}
		msg := model.CommentMessage{
			ID:        msgID,
			ThreadID:  cur.ID,
			Author:    cleanAuthor,
			Body:      cleanBody,
			CreatedAt: msgAt,
			UpdatedAt: msgAt,
		}
		if err := tx.UpsertCommentMessage(ctx, msg); err != nil {
			return err
		}
		cur.UpdatedAt = msgAt
		if err := tx.UpsertCommentThread(ctx, *cur); err != nil {
			return err
		}
		updated, err = tx.GetCommentThread(ctx, cur.ID)
		return err
	}); err != nil {
		return nil, err
	}

	s.publish("comment", target.NoteID, "upsert")
	return s.enrichSingleThreadShortIDs(ctx, updated), nil
}

// EditCommentMessage updates the body text of an existing comment message and returns its parent thread.
func (s *Service) EditCommentMessage(ctx context.Context, messageRef string, body string) (*model.CommentThread, error) {
	cleanBody := strings.TrimSpace(body)
	if cleanBody == "" {
		return nil, &BadRequestError{Message: "comment body is required"}
	}

	msgs, err := s.store.ListCommentMessages(ctx, false)
	if err != nil {
		return nil, err
	}
	targetMsg, err := resolveCommentMessageRef(msgs, messageRef)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	var (
		updated *model.CommentThread
		noteID  string
	)
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		curMsg, err := tx.GetCommentMessage(ctx, targetMsg.ID)
		if err != nil {
			return err
		}
		if curMsg == nil || curMsg.DeletedAt != nil {
			return fmt.Errorf("%w: comment message %q", ErrNotFound, targetMsg.ID)
		}
		curThread, err := tx.GetCommentThread(ctx, curMsg.ThreadID)
		if err != nil {
			return err
		}
		if curThread == nil || curThread.DeletedAt != nil {
			return fmt.Errorf("%w: comment thread %q", ErrNotFound, curMsg.ThreadID)
		}
		noteID = curThread.NoteID

		curMsg.Body = cleanBody
		curMsg.UpdatedAt = nowMs
		if err := tx.UpsertCommentMessage(ctx, *curMsg); err != nil {
			return err
		}
		curThread.UpdatedAt = nowMs
		if err := tx.UpsertCommentThread(ctx, *curThread); err != nil {
			return err
		}
		updated, err = tx.GetCommentThread(ctx, curThread.ID)
		return err
	}); err != nil {
		return nil, err
	}

	s.publish("comment", noteID, "upsert")
	return s.enrichSingleThreadShortIDs(ctx, updated), nil
}

// ResolveCommentThread resolves (resolved=true) or reopens (resolved=false) a comment thread.
func (s *Service) ResolveCommentThread(ctx context.Context, threadRef string, resolved bool, actor string) (*model.CommentThread, error) {
	threads, err := s.store.ListCommentThreads(ctx, false)
	if err != nil {
		return nil, err
	}
	target, err := resolveCommentThreadRef(threads, threadRef)
	if err != nil {
		return nil, err
	}

	cleanActor := strings.TrimSpace(actor)
	if cleanActor == "" {
		cleanActor = "You"
	}
	nowMs := s.nowMs()
	var updated *model.CommentThread

	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		cur, err := tx.GetCommentThread(ctx, target.ID)
		if err != nil {
			return err
		}
		if cur == nil || cur.DeletedAt != nil {
			return fmt.Errorf("%w: comment thread %q", ErrNotFound, target.ID)
		}
		if resolved {
			cur.ResolvedAt = &nowMs
			cur.Resolved = true
			cur.ResolvedBy = cleanActor
		} else {
			cur.ResolvedAt = nil
			cur.Resolved = false
			cur.ResolvedBy = ""
		}
		cur.UpdatedAt = nowMs
		if err := tx.UpsertCommentThread(ctx, *cur); err != nil {
			return err
		}
		updated, err = tx.GetCommentThread(ctx, cur.ID)
		return err
	}); err != nil {
		return nil, err
	}

	s.publish("comment", target.NoteID, "upsert")
	return s.enrichSingleThreadShortIDs(ctx, updated), nil
}

// DeleteComment soft-deletes a comment thread (if ref matches a thread ID/prefix or the first/only
// message of a thread) or soft-deletes an individual reply message.
func (s *Service) DeleteComment(ctx context.Context, ref string) (*DeleteCommentResult, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "comment thread or message id is required"}
	}

	threads, err := s.store.ListCommentThreads(ctx, false)
	if err != nil {
		return nil, err
	}
	msgs, err := s.store.ListCommentMessages(ctx, false)
	if err != nil {
		return nil, err
	}

	matchedThread, threadErr := resolveCommentThreadRef(threads, trimmed)
	if threadErr != nil && !isNotFoundErr(threadErr) {
		return nil, threadErr
	}
	matchedMsg, msgErr := resolveCommentMessageRef(msgs, trimmed)
	if msgErr != nil && !isNotFoundErr(msgErr) {
		// If trimmed uniquely matched a single thread and every prefix-matching message belongs to that
		// exact thread, deleting the thread unambiguously deletes the whole thread.
		if matchedThread != nil {
			allInSameThread := true
			lower := strings.ToLower(trimmed)
			for _, m := range msgs {
				if m.DeletedAt == nil && strings.HasPrefix(strings.ToLower(m.ID), lower) && m.ThreadID != matchedThread.ID {
					allInSameThread = false
					break
				}
			}
			if !allInSameThread {
				return nil, msgErr
			}
			matchedMsg = nil
		} else {
			return nil, msgErr
		}
	}

	if matchedThread != nil && matchedMsg != nil && matchedThread.ID != trimmed && matchedMsg.ID != trimmed {
		if matchedMsg.ThreadID == matchedThread.ID {
			matchedMsg = nil
		} else {
			return nil, fmt.Errorf("%w: identifier %q matches both a comment thread and message", ErrAmbiguousID, ref)
		}
	}
	if matchedThread == nil && matchedMsg == nil {
		return nil, fmt.Errorf("%w: comment %q", ErrNotFound, ref)
	}

	nowMs := s.nowMs()
	var res DeleteCommentResult

	// Case 1: Deleting a thread directly (exact thread match wins over prefix, or matchedThread != nil when matchedMsg == nil).
	if matchedThread != nil && (matchedMsg == nil || matchedThread.ID == trimmed) {
		if err := s.store.WithTx(ctx, func(tx db.Tx) error {
			cur, err := tx.GetCommentThread(ctx, matchedThread.ID)
			if err != nil {
				return err
			}
			if cur == nil || cur.DeletedAt != nil {
				return fmt.Errorf("%w: comment thread %q", ErrNotFound, matchedThread.ID)
			}
			for _, m := range cur.Messages {
				m.DeletedAt = &nowMs
				m.UpdatedAt = nowMs
				if err := tx.UpsertCommentMessage(ctx, m); err != nil {
					return err
				}
			}
			cur.DeletedAt = &nowMs
			cur.UpdatedAt = nowMs
			return tx.UpsertCommentThread(ctx, *cur)
		}); err != nil {
			return nil, err
		}
		res = DeleteCommentResult{
			Deleted:       true,
			ID:            matchedThread.ID,
			ThreadID:      matchedThread.ID,
			NoteID:        matchedThread.NoteID,
			ThreadDeleted: true,
		}
		s.publish("comment", matchedThread.NoteID, "delete")
		return &res, nil
	}

	// Case 2: Deleting a message (if first or only active message in its thread, soft-deletes the whole thread).
	var noteID string
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		curMsg, err := tx.GetCommentMessage(ctx, matchedMsg.ID)
		if err != nil {
			return err
		}
		if curMsg == nil || curMsg.DeletedAt != nil {
			return fmt.Errorf("%w: comment message %q", ErrNotFound, matchedMsg.ID)
		}
		curThread, err := tx.GetCommentThread(ctx, curMsg.ThreadID)
		if err != nil {
			return err
		}
		if curThread == nil || curThread.DeletedAt != nil {
			return fmt.Errorf("%w: comment thread %q", ErrNotFound, curMsg.ThreadID)
		}
		noteID = curThread.NoteID

		isRootOrOnly := len(curThread.Messages) <= 1 || (len(curThread.Messages) > 0 && curThread.Messages[0].ID == curMsg.ID)
		if isRootOrOnly {
			for _, m := range curThread.Messages {
				m.DeletedAt = &nowMs
				m.UpdatedAt = nowMs
				if err := tx.UpsertCommentMessage(ctx, m); err != nil {
					return err
				}
			}
			curThread.DeletedAt = &nowMs
			curThread.UpdatedAt = nowMs
			if err := tx.UpsertCommentThread(ctx, *curThread); err != nil {
				return err
			}
			res = DeleteCommentResult{
				Deleted:       true,
				ID:            curMsg.ID,
				ThreadID:      curThread.ID,
				NoteID:        curThread.NoteID,
				ThreadDeleted: true,
			}
			return nil
		}

		curMsg.DeletedAt = &nowMs
		curMsg.UpdatedAt = nowMs
		if err := tx.UpsertCommentMessage(ctx, *curMsg); err != nil {
			return err
		}
		curThread.UpdatedAt = nowMs
		if err := tx.UpsertCommentThread(ctx, *curThread); err != nil {
			return err
		}
		updatedThread, err := tx.GetCommentThread(ctx, curThread.ID)
		if err != nil {
			return err
		}
		res = DeleteCommentResult{
			Deleted:       true,
			ID:            curMsg.ID,
			ThreadID:      curThread.ID,
			NoteID:        curThread.NoteID,
			ThreadDeleted: false,
			Thread:        updatedThread,
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if res.ThreadDeleted {
		s.publish("comment", noteID, "delete")
	} else {
		s.publish("comment", noteID, "upsert")
	}
	return &res, nil
}

func isNotFoundErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), ErrNotFound.Error())
}

// --- Notion-Style Comment Anchor Reconciliation (Delete / Live Quote Sync / Undo Revival) ---

const anchorDeletedResolvedByPrefix = "__mote_anchor_deleted__:"

func encodeAnchorDeletedResolvedBy(orig string) string {
	if strings.HasPrefix(orig, anchorDeletedResolvedByPrefix) {
		return orig
	}
	return anchorDeletedResolvedByPrefix + orig
}

func decodeAnchorDeletedResolvedBy(v string) (orig string, ok bool) {
	if !strings.HasPrefix(v, anchorDeletedResolvedByPrefix) {
		return v, false
	}
	return strings.TrimPrefix(v, anchorDeletedResolvedByPrefix), true
}

type commentReconcileResult struct {
	Deleted      int
	Revived      int
	QuoteUpdated int
}

func (r commentReconcileResult) changed() bool {
	return r.Deleted > 0 || r.Revived > 0 || r.QuoteUpdated > 0
}

func (r commentReconcileResult) eventAction() string {
	if r.Deleted > 0 && r.Revived == 0 && r.QuoteUpdated == 0 {
		return "delete"
	}
	return "upsert"
}

func extractDocCommentAnchors(rawJSON []byte) (inlineQuotes map[string]string, blockIDs map[string]bool) {
	inlineQuotes = make(map[string]string)
	blockIDs = make(map[string]bool)
	if len(rawJSON) == 0 {
		return inlineQuotes, blockIDs
	}
	var root any
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return inlineQuotes, blockIDs
	}
	var builders map[string]*strings.Builder
	var walk func(node any)
	walk = func(node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		if attrs, okA := m["attrs"].(map[string]any); okA {
			if id, okID := attrs["id"].(string); okID {
				if trimmed := strings.TrimSpace(id); trimmed != "" {
					blockIDs[trimmed] = true
				}
			}
		}
		if typ, _ := m["type"].(string); typ == "text" {
			if txt, _ := m["text"].(string); txt != "" {
				if rawMarks, okM := m["marks"].([]any); okM {
					for _, rm := range rawMarks {
						mm, okMM := rm.(map[string]any)
						if !okMM || mm["type"] != "comment" {
							continue
						}
						attrs, _ := mm["attrs"].(map[string]any)
						tid, _ := attrs["threadId"].(string)
						tid = strings.TrimSpace(tid)
						if tid == "" {
							continue
						}
						if builders == nil {
							builders = make(map[string]*strings.Builder)
						}
						sb, exists := builders[tid]
						if !exists {
							sb = &strings.Builder{}
							builders[tid] = sb
						}
						sb.WriteString(txt)
					}
				}
			}
		}
		if children, okC := m["content"].([]any); okC {
			for _, ch := range children {
				walk(ch)
			}
		}
	}
	walk(root)
	for tid, sb := range builders {
		inlineQuotes[tid] = sb.String()
	}
	return inlineQuotes, blockIDs
}

func findPMNodeByBlockID(node any, blockID string) map[string]any {
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	if attrs, okA := m["attrs"].(map[string]any); okA {
		if id, _ := attrs["id"].(string); strings.TrimSpace(id) == blockID {
			return m
		}
	}
	if children, okC := m["content"].([]any); okC {
		for _, ch := range children {
			if hit := findPMNodeByBlockID(ch, blockID); hit != nil {
				return hit
			}
		}
	}
	return nil
}

// reanchorInlineCommentsForMarkdownDoc preserves active inline comment marks across plain Markdown
// replacements (full-note `mote update` when restrictBlockID == "", or single-block `mote block update`
// scoped strictly to restrictBlockID) whenever their quoted text still appears in the target subtree.
// Quoted text that was removed is left unanchored so reconcileDocumentCommentsTx auto-deletes the thread.
func reanchorInlineCommentsForMarkdownDoc(ctx context.Context, tx db.Tx, noteID string, prevDocJSON, nextDocJSON []byte, restrictBlockID string) []byte {
	threads, err := tx.ListCommentThreadsByNote(ctx, noteID, false)
	if err != nil || len(threads) == 0 {
		return nextDocJSON
	}
	prevQuotes, _ := extractDocCommentAnchors(prevDocJSON)
	if len(prevQuotes) == 0 {
		return nextDocJSON
	}
	var doc map[string]any
	if err := json.Unmarshal(nextDocJSON, &doc); err != nil {
		return nextDocJSON
	}
	target := doc
	if bid := strings.TrimSpace(restrictBlockID); bid != "" {
		target = findPMNodeByBlockID(doc, bid)
		if target == nil {
			return nextDocJSON
		}
	}
	mutated := false
	for _, th := range threads {
		if th.DeletedAt != nil || th.Scope != model.CommentScopeInline {
			continue
		}
		prevQuote, hadPrev := prevQuotes[th.ID]
		if !hadPrev || docHasCommentMark(doc, th.ID) {
			continue
		}
		q := prevQuote
		if strings.TrimSpace(q) == "" {
			q = th.QuoteText
		}
		if strings.TrimSpace(q) == "" {
			continue
		}
		if anchorQuoteInProseMirrorDoc(target, q, th.ID) {
			mutated = true
		} else if trimmed := strings.TrimSpace(q); trimmed != q && anchorQuoteInProseMirrorDoc(target, trimmed, th.ID) {
			mutated = true
		}
	}
	if !mutated {
		return nextDocJSON
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return nextDocJSON
	}
	return encoded
}

// reconcileDocumentCommentsTx enforces Notion-style comment anchor lifecycle inside a note save tx:
//   - Deleting the entire highlighted span (or its containing block) soft-deletes the inline/block thread
//     (tagged in resolved_by while deleted_at IS NOT NULL so it is distinguishable from manual deletes).
//   - Editing text inside a highlighted span keeps quote_text synchronized with the live span text.
//   - Restoring the mark/block via Undo (⌘Z), Cut→Paste (⌘X→⌘V), or Version History restores the
//     auto-deleted thread and only the messages soft-deleted alongside it (never reviving manually
//     deleted threads or previously deleted replies).
func reconcileDocumentCommentsTx(ctx context.Context, tx db.Tx, noteID string, prevDocJSON, nextDocJSON []byte, nowMs int64) (commentReconcileResult, error) {
	var res commentReconcileResult
	threads, err := tx.ListCommentThreadsByNote(ctx, noteID, true)
	if err != nil || len(threads) == 0 {
		return res, err
	}
	prevQuotes, prevBlocks := extractDocCommentAnchors(prevDocJSON)
	nextQuotes, nextBlocks := extractDocCommentAnchors(nextDocJSON)

	softDeleteByAnchor := func(th model.CommentThread) error {
		for _, m := range th.Messages {
			if m.DeletedAt != nil {
				continue
			}
			m.DeletedAt = &nowMs
			m.UpdatedAt = nowMs
			if err := tx.UpsertCommentMessage(ctx, m); err != nil {
				return err
			}
		}
		th.ResolvedBy = encodeAnchorDeletedResolvedBy(th.ResolvedBy)
		th.DeletedAt = &nowMs
		th.UpdatedAt = nowMs
		return tx.UpsertCommentThread(ctx, th)
	}

	for _, th := range threads {
		if th.Scope == model.CommentScopePage {
			continue
		}
		if th.DeletedAt == nil {
			switch th.Scope {
			case model.CommentScopeInline:
				prevQ, hadPrev := prevQuotes[th.ID]
				nextQ, hasNext := nextQuotes[th.ID]
				if hadPrev && !hasNext {
					if err := softDeleteByAnchor(th); err != nil {
						return res, err
					}
					res.Deleted++
				} else if hadPrev && hasNext && nextQ != prevQ && strings.TrimSpace(nextQ) != "" && th.QuoteText != nextQ {
					th.QuoteText = nextQ
					th.UpdatedAt = nowMs
					if err := tx.UpsertCommentThread(ctx, th); err != nil {
						return res, err
					}
					res.QuoteUpdated++
				}
			case model.CommentScopeBlock:
				bid := strings.TrimSpace(th.BlockID)
				if bid != "" && prevBlocks[bid] && !nextBlocks[bid] {
					if err := softDeleteByAnchor(th); err != nil {
						return res, err
					}
					res.Deleted++
				}
			}
			continue
		}

		// Soft-deleted thread: revive ONLY if it was auto-deleted due to anchor removal (never manual delete).
		origResolvedBy, wasAnchorDeleted := decodeAnchorDeletedResolvedBy(th.ResolvedBy)
		if !wasAnchorDeleted {
			continue
		}
		shouldRevive := false
		switch th.Scope {
		case model.CommentScopeInline:
			if nextQ, hasNext := nextQuotes[th.ID]; hasNext {
				shouldRevive = true
				if strings.TrimSpace(nextQ) != "" {
					th.QuoteText = nextQ
				}
			}
		case model.CommentScopeBlock:
			if bid := strings.TrimSpace(th.BlockID); bid != "" && nextBlocks[bid] {
				shouldRevive = true
			}
		}
		if !shouldRevive {
			continue
		}
		threadDelAt := *th.DeletedAt
		for _, m := range th.Messages {
			if m.DeletedAt != nil && *m.DeletedAt == threadDelAt {
				m.DeletedAt = nil
				m.UpdatedAt = nowMs
				if err := tx.UpsertCommentMessage(ctx, m); err != nil {
					return res, err
				}
			}
		}
		th.DeletedAt = nil
		th.ResolvedBy = origResolvedBy
		th.UpdatedAt = nowMs
		if err := tx.UpsertCommentThread(ctx, th); err != nil {
			return res, err
		}
		res.Revived++
	}
	return res, nil
}

// --- Smart ProseMirror Quote Anchoring ---

func docHasCommentMark(node any, threadID string) bool {
	switch v := node.(type) {
	case map[string]any:
		if rawMarks, ok := v["marks"].([]any); ok {
			for _, rm := range rawMarks {
				m, ok := rm.(map[string]any)
				if !ok {
					continue
				}
				if typ, _ := m["type"].(string); typ == "comment" {
					if attrs, ok := m["attrs"].(map[string]any); ok {
						if tid, _ := attrs["threadId"].(string); tid == threadID {
							return true
						}
					}
				}
			}
		}
		if children, ok := v["content"].([]any); ok {
			for _, ch := range children {
				if docHasCommentMark(ch, threadID) {
					return true
				}
			}
		}
	case []any:
		for _, item := range v {
			if docHasCommentMark(item, threadID) {
				return true
			}
		}
	}
	return false
}

func anchorQuoteInProseMirrorDoc(node map[string]any, quote, threadID string) bool {
	if node == nil || quote == "" || threadID == "" {
		return false
	}
	typ, _ := node["type"].(string)
	if typ == "codeBlock" {
		return false
	}
	children, ok := node["content"].([]any)
	if !ok || len(children) == 0 {
		return false
	}

	hasInlineText := false
	for _, ch := range children {
		if cm, ok := ch.(map[string]any); ok {
			if ct, _ := cm["type"].(string); ct == "text" {
				hasInlineText = true
				break
			}
		}
	}

	if hasInlineText {
		type spanSlot struct {
			node   map[string]any
			isText bool
			text   string
			start  int
			end    int
		}
		slots := make([]spanSlot, 0, len(children))
		var sb strings.Builder
		for _, ch := range children {
			cm, ok := ch.(map[string]any)
			if !ok {
				continue
			}
			ct, _ := cm["type"].(string)
			start := sb.Len()
			switch ct {
			case "text":
				txt, _ := cm["text"].(string)
				sb.WriteString(txt)
				slots = append(slots, spanSlot{
					node:   cm,
					isText: true,
					text:   txt,
					start:  start,
					end:    sb.Len(),
				})
			case "hardBreak":
				sb.WriteByte('\n')
				slots = append(slots, spanSlot{
					node:   cm,
					isText: false,
					start:  start,
					end:    sb.Len(),
				})
			default:
				// Non-text inline atom (noteLink / inlineMath): write sentinel so quotes do not split atoms.
				sb.WriteByte(0)
				slots = append(slots, spanSlot{
					node:   cm,
					isText: false,
					start:  start,
					end:    sb.Len(),
				})
			}
		}

		concat := sb.String()
		matchStart := strings.Index(concat, quote)
		if matchStart >= 0 {
			matchEnd := matchStart + len(quote)
			newContent := make([]any, 0, len(slots)+2)
			for _, sl := range slots {
				if !sl.isText || sl.end <= matchStart || sl.start >= matchEnd {
					newContent = append(newContent, sl.node)
					continue
				}
				localStart := max(0, matchStart-sl.start)
				localEnd := min(len(sl.text), matchEnd-sl.start)
				if localStart > 0 {
					newContent = append(newContent, clonePMTextNode(sl.node, sl.text[:localStart], ""))
				}
				if localEnd > localStart {
					newContent = append(newContent, clonePMTextNode(sl.node, sl.text[localStart:localEnd], threadID))
				}
				if localEnd < len(sl.text) {
					newContent = append(newContent, clonePMTextNode(sl.node, sl.text[localEnd:], ""))
				}
			}
			node["content"] = newContent
			return true
		}
		return false
	}

	for _, ch := range children {
		if cm, ok := ch.(map[string]any); ok {
			if anchorQuoteInProseMirrorDoc(cm, quote, threadID) {
				return true
			}
		}
	}
	return false
}

func clonePMTextNode(orig map[string]any, text string, addCommentThreadID string) map[string]any {
	out := make(map[string]any, len(orig)+1)
	for k, v := range orig {
		if k == "marks" || k == "text" {
			continue
		}
		out[k] = v
	}
	out["type"] = "text"
	out["text"] = text

	var marks []any
	if existing, ok := orig["marks"].([]any); ok && len(existing) > 0 {
		marks = make([]any, 0, len(existing)+1)
		for _, rm := range existing {
			if mm, ok := rm.(map[string]any); ok {
				cp := make(map[string]any, len(mm))
				for mk, mv := range mm {
					cp[mk] = mv
				}
				marks = append(marks, cp)
			} else {
				marks = append(marks, rm)
			}
		}
	}
	if addCommentThreadID != "" {
		marks = append(marks, map[string]any{
			"type":  "comment",
			"attrs": map[string]any{"threadId": addCommentThreadID},
		})
	}
	if len(marks) > 0 {
		out["marks"] = marks
	}
	return out
}
