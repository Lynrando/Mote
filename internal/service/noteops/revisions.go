package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	defaultRevisionInterval = 5 * time.Minute
	defaultMaxRevisions     = 40
)

// NoteRevisionSummary is the compact snapshot metadata returned by GET /api/v1/notes/{id}/revisions.
type NoteRevisionSummary struct {
	ID        string `json:"id"`
	ShortID   string `json:"short_id"`
	NoteID    string `json:"note_id"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	PlainText string `json:"plain_text"`
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"created_at"`
}

// NoteRevisionDetail is the full snapshot returned by GET /api/v1/notes/{id}/revisions/{revId}.
type NoteRevisionDetail struct {
	ID          string          `json:"id"`
	NoteID      string          `json:"note_id"`
	Title       string          `json:"title"`
	ContentJSON json.RawMessage `json:"content_json"`
	Markdown    string          `json:"markdown"`
	PlainText   string          `json:"plain_text"`
	Excerpt     string          `json:"excerpt"`
	Reason      string          `json:"reason"`
	CreatedAt   int64           `json:"created_at"`
}

// maybeSnapshotRevisionTx silently snapshots the previous note state when title or content_json
// changed substantively and either no snapshot exists yet or >= revisionInterval has elapsed
// since the most recent snapshot. Automatically prunes older revisions beyond maxRevisions.
func (s *Service) maybeSnapshotRevisionTx(ctx context.Context, tx db.Tx, existing, updated model.Note, nowMs int64) error {
	if !hasSubstantiveContentChange(existing, updated) {
		return nil
	}
	intervalMs := s.revisionInterval.Milliseconds()
	if intervalMs > 0 {
		if fast, ok := tx.(latestRevisionTimeGetter); ok {
			latestCreatedAt, found, err := fast.GetLatestNoteRevisionCreatedAt(ctx, existing.ID)
			if err != nil {
				return err
			}
			if found && (nowMs-latestCreatedAt) < intervalMs {
				return nil
			}
			_, err = s.recordRevisionTx(ctx, tx, existing, "auto", nowMs)
			return err
		}
	}
	latest, err := tx.GetLatestNoteRevision(ctx, existing.ID)
	if err != nil {
		return err
	}
	if latest != nil && intervalMs > 0 && (nowMs-latest.CreatedAt) < intervalMs {
		return nil
	}
	_, err = s.recordRevisionTx(ctx, tx, existing, "auto", nowMs)
	return err
}

func hasSubstantiveContentChange(oldNote, newNote model.Note) bool {
	if oldNote.Title != newNote.Title {
		return true
	}
	return !bytes.Equal(bytes.TrimSpace(oldNote.ContentJSON), bytes.TrimSpace(newNote.ContentJSON))
}

func (s *Service) recordRevisionTx(ctx context.Context, tx db.Tx, snapshot model.Note, reason string, nowMs int64) (model.NoteRevision, error) {
	content := snapshot.ContentJSON
	if len(bytes.TrimSpace(content)) == 0 {
		content = json.RawMessage(tiptap.EmptyDocBytes())
	}
	plainText := snapshot.PlainText
	if plainText == "" {
		plainText, _, _, _ = tiptap.ExtractProjection(content)
	}
	rev := model.NoteRevision{
		ID:          model.NewUUIDv7(),
		NoteID:      snapshot.ID,
		Title:       snapshot.Title,
		ContentJSON: content,
		PlainText:   plainText,
		Reason:      reason,
		CreatedAt:   nowMs,
	}
	if err := tx.InsertNoteRevision(ctx, rev); err != nil {
		return model.NoteRevision{}, err
	}
	keep := s.maxRevisions
	if keep <= 0 {
		keep = defaultMaxRevisions
	}
	if err := tx.PruneNoteRevisions(ctx, snapshot.ID, keep); err != nil {
		return model.NoteRevision{}, err
	}
	return rev, nil
}

// CreateNoteRevision immediately saves the note's current persisted state as a "manual"
// revision snapshot, bypassing the automatic revision interval throttle.
func (s *Service) CreateNoteRevision(ctx context.Context, noteRef string) (*NoteRevisionSummary, error) {
	existing, err := s.getFullNoteByRefOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	var rev model.NoteRevision
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		var recErr error
		rev, recErr = s.recordRevisionTx(ctx, tx, *existing, "manual", nowMs)
		return recErr
	})
	if err != nil {
		return nil, err
	}
	shortID := rev.ID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	return &NoteRevisionSummary{
		ID:        rev.ID,
		ShortID:   shortID,
		NoteID:    rev.NoteID,
		Title:     rev.Title,
		Excerpt:   tiptap.BuildExcerpt(rev.PlainText, 200),
		PlainText: rev.PlainText,
		Reason:    rev.Reason,
		CreatedAt: rev.CreatedAt,
	}, nil
}

// ListNoteRevisions returns up to maxRevisions snapshots for a note ordered newest first.
func (s *Service) ListNoteRevisions(ctx context.Context, idOrPrefix string) ([]NoteRevisionSummary, error) {
	note, err := s.getFullNoteByRefOrTitle(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}
	keep := s.maxRevisions
	if keep <= 0 {
		keep = defaultMaxRevisions
	}
	var rows []model.NoteRevision
	if metaLister, ok := s.store.(revisionsMetadataLister); ok {
		rows, err = metaLister.ListNoteRevisionsMetadata(ctx, note.ID, keep)
	} else {
		rows, err = s.store.ListNoteRevisions(ctx, note.ID, keep)
	}
	if err != nil {
		return nil, err
	}
	out := make([]NoteRevisionSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, NoteRevisionSummary{
			ID:        r.ID,
			ShortID:   uniqueRevisionPrefix(rows, r.ID),
			NoteID:    r.NoteID,
			Title:     r.Title,
			Excerpt:   tiptap.BuildExcerpt(r.PlainText, 200),
			PlainText: r.PlainText,
			Reason:    r.Reason,
			CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// GetNoteRevision returns a single full revision snapshot (including content_json and markdown) by ID or unique prefix.
func (s *Service) GetNoteRevision(ctx context.Context, idOrPrefix, revID string) (*NoteRevisionDetail, error) {
	note, err := s.getFullNoteByRefOrTitle(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}
	rev, err := s.resolveNoteRevisionRef(ctx, note.ID, revID)
	if err != nil {
		return nil, err
	}
	content := rev.ContentJSON
	if len(bytes.TrimSpace(content)) == 0 {
		content = json.RawMessage(tiptap.EmptyDocBytes())
	}
	md := tiptap.DocToMarkdown(content)
	if md == "" && rev.PlainText != "" {
		md = rev.PlainText
	}
	return &NoteRevisionDetail{
		ID:          rev.ID,
		NoteID:      rev.NoteID,
		Title:       rev.Title,
		ContentJSON: content,
		Markdown:    md,
		PlainText:   rev.PlainText,
		Excerpt:     tiptap.BuildExcerpt(rev.PlainText, 200),
		Reason:      rev.Reason,
		CreatedAt:   rev.CreatedAt,
	}, nil
}

// RestoreNoteRevision saves the note's current state as a "before_restore" revision,
// restores title & content_json from revID (or unique prefix), recalculates projections & note_links,
// broadcasts SSE, and returns the latest NoteDetail.
func (s *Service) RestoreNoteRevision(ctx context.Context, idOrPrefix, revID string) (*NoteDetail, error) {
	restored, _, err := s.RestoreNoteRevisionWithBackup(ctx, idOrPrefix, revID)
	return restored, err
}

// RestoreNoteRevisionWithBackup saves the note's current state as a "before_restore" revision,
// restores title & content_json from revIDOrPrefix (ID or unique prefix), recalculates projections
// and note_links, broadcasts SSE, and returns both the latest NoteDetail and the ID of the newly
// persisted "before_restore" backup revision for deterministic undo.
func (s *Service) RestoreNoteRevisionWithBackup(ctx context.Context, noteRef, revIDOrPrefix string) (restoredDetail *NoteDetail, backupRevisionID string, err error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, "", err
	}
	rev, err := s.resolveNoteRevisionRef(ctx, existing.ID, revIDOrPrefix)
	if err != nil {
		return nil, "", err
	}

	normDoc, err := tiptap.NormalizeDocJSON(rev.ContentJSON)
	if err != nil {
		return nil, "", &BadRequestError{Message: "invalid revision content_json: " + err.Error()}
	}

	nowMs := s.nowMs()
	resolvedDoc, noteLinks, _, err := ws.resolveAndBuildNoteLinks(existing.ID, existing.FolderID, existing.DatabaseID, normDoc, nowMs)
	if err != nil {
		return nil, "", &BadRequestError{Message: err.Error()}
	}
	plainText, excerpt, coverHash, _ := tiptap.ExtractProjection(resolvedDoc)

	restored := *existing
	restored.Title = rev.Title
	restored.ContentJSON = json.RawMessage(resolvedDoc)
	restored.PlainText = plainText
	restored.Excerpt = excerpt
	restored.CoverBlobHash = coverHash
	restored.UpdatedAt = nowMs

	var commentRec commentReconcileResult
	var backupRev model.NoteRevision
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		// Always snapshot the current state before restoring so the restore can itself be undone.
		var recErr error
		backupRev, recErr = s.recordRevisionTx(ctx, tx, *existing, "before_restore", nowMs)
		if recErr != nil {
			return recErr
		}
		if err := tx.UpsertNote(ctx, restored); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, restored.ID, noteLinks); err != nil {
			return err
		}
		rec, recErr := reconcileDocumentCommentsTx(ctx, tx, restored.ID, existing.ContentJSON, restored.ContentJSON, nowMs)
		if recErr != nil {
			return recErr
		}
		commentRec = rec
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	if restored.DeletedAt == nil && effectiveNoteTitle(*existing) != effectiveNoteTitle(restored) {
		_, _ = s.ResolvePendingLinksForNote(ctx, restored.ID)
	}

	s.publish("note", restored.ID, "upsert")
	if commentRec.changed() {
		s.publish("comment", restored.ID, commentRec.eventAction())
	}
	detail, err := s.GetNote(ctx, restored.ID)
	if err != nil {
		return nil, "", err
	}
	return detail, backupRev.ID, nil
}
