package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

// --- SQLStore read methods for Comments ---

func (s *SQLStore) ListCommentThreadsByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error) {
	return listCommentThreadsByNote(ctx, s.readDB(ctx), noteID, includeDeleted)
}

func (s *SQLStore) ListCommentThreads(ctx context.Context, includeDeleted bool) ([]model.CommentThread, error) {
	return listCommentThreads(ctx, s.readDB(ctx), includeDeleted)
}

func (s *SQLStore) GetCommentThread(ctx context.Context, id string) (*model.CommentThread, error) {
	return getCommentThread(ctx, s.readDB(ctx), id)
}

// GetCommentThreadByID performs a single-row lookup for a comment thread and its active messages.
func (s *SQLStore) GetCommentThreadByID(ctx context.Context, id string) (*model.CommentThread, error) {
	return getCommentThread(ctx, s.readDB(ctx), id)
}

// ListAllCommentIDs returns active thread and message IDs without loading message bodies or thread quotes.
func (s *SQLStore) ListAllCommentIDs(ctx context.Context) (threadIDs []string, messageIDs []string, err error) {
	q := s.readDB(ctx)
	threadIDs, err = queryStringIDs(ctx, q, `SELECT id FROM comment_threads WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, nil, err
	}
	messageIDs, err = queryStringIDs(ctx, q, `SELECT id FROM comment_messages WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, nil, err
	}
	return threadIDs, messageIDs, nil
}

func (s *SQLStore) ListCommentMessages(ctx context.Context, includeDeleted bool) ([]model.CommentMessage, error) {
	return listCommentMessages(ctx, s.readDB(ctx), includeDeleted)
}

func (s *SQLStore) GetCommentMessage(ctx context.Context, id string) (*model.CommentMessage, error) {
	return getCommentMessage(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListAllOpenCommentCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT t.note_id, COUNT(*)
		FROM comment_threads t
		INNER JOIN notes n ON n.id = t.note_id
		WHERE t.deleted_at IS NULL
		  AND n.deleted_at IS NULL
		GROUP BY t.note_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var (
			noteID string
			cnt    int
		)
		if err := rows.Scan(&noteID, &cnt); err != nil {
			return nil, err
		}
		if cnt > 0 {
			counts[noteID] = cnt
		}
	}
	return counts, rows.Err()
}

// --- sqlTx methods for Comments ---

func (t *sqlTx) ListCommentThreadsByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error) {
	return listCommentThreadsByNote(ctx, t.tx, noteID, includeDeleted)
}

// ListCommentThreadHeadersByNote returns comment thread metadata without querying comment_messages.
func (t *sqlTx) ListCommentThreadHeadersByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error) {
	return listCommentThreadHeadersByNote(ctx, t.tx, noteID, includeDeleted)
}

// ListCommentMessagesByThread loads messages for a single thread inside a write transaction.
func (t *sqlTx) ListCommentMessagesByThread(ctx context.Context, threadID string, includeDeleted bool) ([]model.CommentMessage, error) {
	return listCommentMessagesByThread(ctx, t.tx, threadID, includeDeleted)
}

func (t *sqlTx) ListCommentThreads(ctx context.Context, includeDeleted bool) ([]model.CommentThread, error) {
	return listCommentThreads(ctx, t.tx, includeDeleted)
}

func (t *sqlTx) GetCommentThread(ctx context.Context, id string) (*model.CommentThread, error) {
	return getCommentThread(ctx, t.tx, id)
}

func (t *sqlTx) UpsertCommentThread(ctx context.Context, th model.CommentThread) error {
	scope := strings.TrimSpace(th.Scope)
	if scope == "" {
		scope = model.CommentScopeInline
	}
	th.Scope = scope
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO comment_threads (id, note_id, scope, block_id, quote_text, resolved_at, resolved_by, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			note_id     = excluded.note_id,
			scope       = excluded.scope,
			block_id    = excluded.block_id,
			quote_text  = excluded.quote_text,
			resolved_at = excluded.resolved_at,
			resolved_by = excluded.resolved_by,
			updated_at  = excluded.updated_at,
			deleted_at  = excluded.deleted_at
	`, th.ID, th.NoteID, scope, th.BlockID, th.QuoteText, int64PtrArg(th.ResolvedAt), th.ResolvedBy, th.CreatedAt, th.UpdatedAt, int64PtrArg(th.DeletedAt))
	if err != nil {
		return err
	}
	outboxThread := th
	outboxThread.Messages = nil
	outboxThread.ShortID = ""
	outboxThread.Resolved = false
	return t.recordOutbox(ctx, SyncEntityCommentThread, th.ID, SyncOpUpsert, outboxThread)
}

func (t *sqlTx) DeleteCommentThreadRow(ctx context.Context, id string) error {
	var msgIDs []string
	if t.capturing() {
		var err error
		msgIDs, err = queryStringIDs(ctx, t.tx, `SELECT id FROM comment_messages WHERE thread_id = ?`, id)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM comment_messages WHERE thread_id = ?`, id); err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM comment_threads WHERE id = ?`, id); err != nil {
		return err
	}
	for _, mid := range msgIDs {
		if err := t.recordOutbox(ctx, SyncEntityCommentMessage, mid, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return t.recordOutbox(ctx, SyncEntityCommentThread, id, SyncOpTombstone, nil)
}

func (t *sqlTx) DeleteCommentThreadsByNote(ctx context.Context, noteID string) error {
	var threadIDs, msgIDs []string
	if t.capturing() {
		var err error
		threadIDs, err = queryStringIDs(ctx, t.tx, `SELECT id FROM comment_threads WHERE note_id = ?`, noteID)
		if err != nil {
			return err
		}
		msgIDs, err = queryStringIDs(ctx, t.tx, `
			SELECT id FROM comment_messages
			WHERE thread_id IN (SELECT id FROM comment_threads WHERE note_id = ?)
		`, noteID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		DELETE FROM comment_messages
		WHERE thread_id IN (SELECT id FROM comment_threads WHERE note_id = ?)
	`, noteID); err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM comment_threads WHERE note_id = ?`, noteID); err != nil {
		return err
	}
	for _, mid := range msgIDs {
		if err := t.recordOutbox(ctx, SyncEntityCommentMessage, mid, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	for _, tid := range threadIDs {
		if err := t.recordOutbox(ctx, SyncEntityCommentThread, tid, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) ListCommentMessages(ctx context.Context, includeDeleted bool) ([]model.CommentMessage, error) {
	return listCommentMessages(ctx, t.tx, includeDeleted)
}

func (t *sqlTx) GetCommentMessage(ctx context.Context, id string) (*model.CommentMessage, error) {
	return getCommentMessage(ctx, t.tx, id)
}

func (t *sqlTx) UpsertCommentMessage(ctx context.Context, msg model.CommentMessage) error {
	author := strings.TrimSpace(msg.Author)
	if author == "" {
		author = "You"
	}
	msg.Author = author
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO comment_messages (id, thread_id, author, body, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			thread_id  = excluded.thread_id,
			author     = excluded.author,
			body       = excluded.body,
			updated_at = excluded.updated_at,
			deleted_at = excluded.deleted_at
	`, msg.ID, msg.ThreadID, author, msg.Body, msg.CreatedAt, msg.UpdatedAt, int64PtrArg(msg.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityCommentMessage, msg.ID, SyncOpUpsert, msg)
}

func (t *sqlTx) DeleteCommentMessageRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM comment_messages WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityCommentMessage, id, SyncOpTombstone, nil)
}

// --- Shared query helpers ---

func listCommentThreadHeadersByNote(ctx context.Context, q queryable, noteID string, includeDeleted bool) ([]model.CommentThread, error) {
	query := `
		SELECT id, note_id, scope, block_id, quote_text, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM comment_threads
		WHERE note_id = ?
	`
	if !includeDeleted {
		query += ` AND deleted_at IS NULL`
	}
	query += ` ORDER BY created_at ASC, id ASC`

	rows, err := q.QueryContext(ctx, query, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads, err := scanCommentThreads(rows)
	if err != nil {
		return nil, err
	}
	if len(threads) == 0 {
		return []model.CommentThread{}, nil
	}
	return threads, nil
}

func listCommentMessagesByThread(ctx context.Context, q queryable, threadID string, includeDeleted bool) ([]model.CommentMessage, error) {
	query := `
		SELECT id, thread_id, author, body, created_at, updated_at, deleted_at
		FROM comment_messages
		WHERE thread_id = ?
	`
	if !includeDeleted {
		query += ` AND deleted_at IS NULL`
	}
	query += ` ORDER BY created_at ASC, id ASC`
	rows, err := q.QueryContext(ctx, query, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCommentMessages(rows)
}

func listCommentThreadsByNote(ctx context.Context, q queryable, noteID string, includeDeleted bool) ([]model.CommentThread, error) {
	threads, err := listCommentThreadHeadersByNote(ctx, q, noteID, includeDeleted)
	if err != nil || len(threads) == 0 {
		return threads, err
	}

	msgQuery := `
		SELECT m.id, m.thread_id, m.author, m.body, m.created_at, m.updated_at, m.deleted_at
		FROM comment_messages m
		INNER JOIN comment_threads t ON t.id = m.thread_id
		WHERE t.note_id = ?
	`
	if !includeDeleted {
		msgQuery += ` AND t.deleted_at IS NULL AND m.deleted_at IS NULL`
	}
	msgQuery += ` ORDER BY m.created_at ASC, m.id ASC`

	mRows, err := q.QueryContext(ctx, msgQuery, noteID)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	msgs, err := scanCommentMessages(mRows)
	if err != nil {
		return nil, err
	}
	attachMessagesToThreads(threads, msgs)
	return threads, nil
}

func listCommentThreads(ctx context.Context, q queryable, includeDeleted bool) ([]model.CommentThread, error) {
	query := `
		SELECT id, note_id, scope, block_id, quote_text, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM comment_threads
	`
	if !includeDeleted {
		query += ` WHERE deleted_at IS NULL`
	}
	query += ` ORDER BY created_at ASC, id ASC`

	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads, err := scanCommentThreads(rows)
	if err != nil {
		return nil, err
	}
	if len(threads) == 0 {
		return []model.CommentThread{}, nil
	}

	msgs, err := listCommentMessages(ctx, q, includeDeleted)
	if err != nil {
		return nil, err
	}
	attachMessagesToThreads(threads, msgs)
	return threads, nil
}

func getCommentThread(ctx context.Context, q queryable, id string) (*model.CommentThread, error) {
	var (
		th    model.CommentThread
		resAt sql.NullInt64
		delAt sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, note_id, scope, block_id, quote_text, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM comment_threads
		WHERE id = ?
	`, id).Scan(
		&th.ID,
		&th.NoteID,
		&th.Scope,
		&th.BlockID,
		&th.QuoteText,
		&resAt,
		&th.ResolvedBy,
		&th.CreatedAt,
		&th.UpdatedAt,
		&delAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	th.ResolvedAt = nullInt64Ptr(resAt)
	th.Resolved = th.ResolvedAt != nil
	th.DeletedAt = nullInt64Ptr(delAt)
	if len(th.ID) >= 8 {
		th.ShortID = th.ID[:8]
	} else {
		th.ShortID = th.ID
	}

	mRows, err := q.QueryContext(ctx, `
		SELECT id, thread_id, author, body, created_at, updated_at, deleted_at
		FROM comment_messages
		WHERE thread_id = ? AND deleted_at IS NULL
		ORDER BY created_at ASC, id ASC
	`, id)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	msgs, err := scanCommentMessages(mRows)
	if err != nil {
		return nil, err
	}
	if msgs == nil {
		msgs = []model.CommentMessage{}
	}
	th.Messages = msgs
	return &th, nil
}

func listCommentMessages(ctx context.Context, q queryable, includeDeleted bool) ([]model.CommentMessage, error) {
	query := `
		SELECT id, thread_id, author, body, created_at, updated_at, deleted_at
		FROM comment_messages
	`
	if !includeDeleted {
		query += ` WHERE deleted_at IS NULL`
	}
	query += ` ORDER BY created_at ASC, id ASC`

	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCommentMessages(rows)
}

func getCommentMessage(ctx context.Context, q queryable, id string) (*model.CommentMessage, error) {
	var (
		m     model.CommentMessage
		delAt sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, thread_id, author, body, created_at, updated_at, deleted_at
		FROM comment_messages
		WHERE id = ?
	`, id).Scan(&m.ID, &m.ThreadID, &m.Author, &m.Body, &m.CreatedAt, &m.UpdatedAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.DeletedAt = nullInt64Ptr(delAt)
	if len(m.ID) >= 8 {
		m.ShortID = m.ID[:8]
	} else {
		m.ShortID = m.ID
	}
	return &m, nil
}

func scanCommentThreads(rows *sql.Rows) ([]model.CommentThread, error) {
	out := make([]model.CommentThread, 0)
	for rows.Next() {
		var (
			th    model.CommentThread
			resAt sql.NullInt64
			delAt sql.NullInt64
		)
		if err := rows.Scan(
			&th.ID,
			&th.NoteID,
			&th.Scope,
			&th.BlockID,
			&th.QuoteText,
			&resAt,
			&th.ResolvedBy,
			&th.CreatedAt,
			&th.UpdatedAt,
			&delAt,
		); err != nil {
			return nil, err
		}
		th.ResolvedAt = nullInt64Ptr(resAt)
		th.Resolved = th.ResolvedAt != nil
		th.DeletedAt = nullInt64Ptr(delAt)
		if len(th.ID) >= 8 {
			th.ShortID = th.ID[:8]
		} else {
			th.ShortID = th.ID
		}
		th.Messages = []model.CommentMessage{}
		out = append(out, th)
	}
	return out, rows.Err()
}

func scanCommentMessages(rows *sql.Rows) ([]model.CommentMessage, error) {
	out := make([]model.CommentMessage, 0)
	for rows.Next() {
		var (
			m     model.CommentMessage
			delAt sql.NullInt64
		)
		if err := rows.Scan(&m.ID, &m.ThreadID, &m.Author, &m.Body, &m.CreatedAt, &m.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		m.DeletedAt = nullInt64Ptr(delAt)
		if len(m.ID) >= 8 {
			m.ShortID = m.ID[:8]
		} else {
			m.ShortID = m.ID
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func attachMessagesToThreads(threads []model.CommentThread, msgs []model.CommentMessage) {
	byThread := make(map[string][]model.CommentMessage, len(threads))
	for _, m := range msgs {
		byThread[m.ThreadID] = append(byThread[m.ThreadID], m)
	}
	for i := range threads {
		if list, ok := byThread[threads[i].ID]; ok {
			threads[i].Messages = list
		} else if threads[i].Messages == nil {
			threads[i].Messages = []model.CommentMessage{}
		}
	}
}
