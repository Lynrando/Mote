package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/Lynrando/Mote/internal/model"
)

type queryable interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SQLStore implements Store over dual-pool SQLite (1 writer connection + N read-only connections).
type SQLStore struct {
	writer *sql.DB
	reader *sql.DB

	syncMu           sync.RWMutex
	syncCapture      bool
	hlc              *hlcClock
	onLocalSyncWrite func()
}

// NewSQLStore wraps pre-configured writer and reader *sql.DB handles.
func NewSQLStore(writer, reader *sql.DB) *SQLStore {
	if reader == nil {
		reader = writer
	}
	return &SQLStore{
		writer: writer,
		reader: reader,
	}
}

func (s *SQLStore) Close() error {
	var firstErr error
	if s.reader != nil && s.reader != s.writer {
		if err := s.reader.Close(); err != nil {
			firstErr = err
		}
	}
	if s.writer != nil {
		if err := s.writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *SQLStore) Ping(ctx context.Context) error {
	if err := s.writer.PingContext(ctx); err != nil {
		return err
	}
	if s.reader != nil && s.reader != s.writer {
		return s.reader.PingContext(ctx)
	}
	return nil
}

func (s *SQLStore) WithTx(ctx context.Context, fn func(tx Tx) error) error {
	return s.withTxOpts(ctx, false, fn)
}

// EnsureBuiltinTagsProperty creates the deterministic global Tags property definition if absent.
func (s *SQLStore) EnsureBuiltinTagsProperty(ctx context.Context, nowMs int64) error {
	return s.WithTx(ctx, func(tx Tx) error {
		existing, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
		if err != nil {
			return err
		}
		if existing != nil && existing.DeletedAt == nil {
			return nil
		}
		cfg := `{"options":{}}`
		createdAt := nowMs
		if existing != nil {
			if existing.ConfigJSON != "" {
				cfg = existing.ConfigJSON
			}
			createdAt = existing.CreatedAt
		}
		return tx.UpsertPropertyDef(ctx, model.PropertyDefinition{
			ID:         model.SysPropTagsID,
			DatabaseID: nil,
			Name:       model.SysPropTagsName,
			Type:       "multi_select",
			ConfigJSON: cfg,
			SortOrder:  "a0",
			CreatedAt:  createdAt,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		})
	})
}

// --- Read methods (Reader Pool) ---

func (s *SQLStore) ListFolders(ctx context.Context) ([]model.Folder, error) {
	return listFolders(ctx, s.reader)
}

func (s *SQLStore) GetFolder(ctx context.Context, id string) (*model.Folder, error) {
	return getFolder(ctx, s.reader, id)
}

func (s *SQLStore) ListDatabases(ctx context.Context) ([]model.Database, error) {
	return listDatabases(ctx, s.reader)
}

func (s *SQLStore) GetDatabase(ctx context.Context, id string) (*model.Database, error) {
	return getDatabase(ctx, s.reader, id)
}

func (s *SQLStore) ListPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error) {
	return listPropertyDefs(ctx, s.reader)
}

func (s *SQLStore) GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error) {
	return getPropertyDef(ctx, s.reader, id)
}

func (s *SQLStore) ListViews(ctx context.Context) ([]model.View, error) {
	return listViews(ctx, s.reader)
}

func (s *SQLStore) GetView(ctx context.Context, id string) (*model.View, error) {
	return getView(ctx, s.reader, id)
}

func (s *SQLStore) ListNotes(ctx context.Context) ([]model.Note, error) {
	return listNotes(ctx, s.reader)
}

// ListNotesMetadata returns all notes omitting heavy content_json and plain_text columns
// for fast workspace snapshot loading and metadata lookups.
func (s *SQLStore) ListNotesMetadata(ctx context.Context) ([]model.Note, error) {
	return listNotesMetadata(ctx, s.reader)
}

func (s *SQLStore) GetNote(ctx context.Context, id string) (*model.Note, error) {
	return getNote(ctx, s.reader, id)
}

func (s *SQLStore) ListNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error) {
	return listNotePropertyValues(ctx, s.reader)
}

func (s *SQLStore) ListNotePropertyValuesByNote(ctx context.Context, noteID string) ([]model.NotePropertyValue, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		WHERE note_id = ?
		ORDER BY property_id ASC
	`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotePropertyValues(rows)
}

func (s *SQLStore) GetBlob(ctx context.Context, sha256 string) (*model.Blob, error) {
	return getBlob(ctx, s.reader, sha256)
}

func (s *SQLStore) ListBlobs(ctx context.Context) ([]model.Blob, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT sha256, object_key, size_bytes, mime_type, width, height, created_at
		FROM blobs
		ORDER BY sha256 ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Blob
	for rows.Next() {
		var (
			b model.Blob
			w sql.NullInt64
			h sql.NullInt64
		)
		if err := rows.Scan(&b.SHA256, &b.ObjectKey, &b.SizeBytes, &b.MimeType, &w, &h, &b.CreatedAt); err != nil {
			return nil, err
		}
		b.Width = nullIntPtr(w)
		b.Height = nullIntPtr(h)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *SQLStore) ListTemplates(ctx context.Context) ([]model.Template, error) {
	return listTemplates(ctx, s.reader)
}

func (s *SQLStore) GetTemplate(ctx context.Context, id string) (*model.Template, error) {
	return getTemplate(ctx, s.reader, id)
}

func (s *SQLStore) ReplaceNoteLinks(ctx context.Context, sourceNoteID string, links []model.NoteLink) error {
	return s.WithTx(ctx, func(tx Tx) error {
		return tx.ReplaceNoteLinks(ctx, sourceNoteID, links)
	})
}

func (s *SQLStore) ListBacklinks(ctx context.Context, targetNoteID string) ([]model.NoteLink, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT l.source_note_id, l.target_note_id, l.heading, l.context, l.created_at
		FROM note_links l
		INNER JOIN notes src ON src.id = l.source_note_id
		WHERE l.target_note_id = ?
		  AND src.deleted_at IS NULL
		ORDER BY src.updated_at DESC, l.source_note_id DESC, l.heading ASC
	`, targetNoteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNoteLinks(rows)
}

func (s *SQLStore) ListOutlinks(ctx context.Context, sourceNoteID string) ([]model.NoteLink, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT source_note_id, target_note_id, heading, context, created_at
		FROM note_links
		WHERE source_note_id = ?
		ORDER BY created_at ASC, target_note_id ASC, heading ASC
	`, sourceNoteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNoteLinks(rows)
}

func (s *SQLStore) GetBacklinkCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT l.target_note_id, COUNT(*)
		FROM note_links l
		INNER JOIN notes src ON src.id = l.source_note_id
		INNER JOIN notes dst ON dst.id = l.target_note_id
		WHERE src.deleted_at IS NULL
		  AND dst.deleted_at IS NULL
		GROUP BY l.target_note_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var (
			targetID string
			cnt      int
		)
		if err := rows.Scan(&targetID, &cnt); err != nil {
			return nil, err
		}
		if cnt > 0 {
			counts[targetID] = cnt
		}
	}
	return counts, rows.Err()
}

func (s *SQLStore) ListNoteRevisions(ctx context.Context, noteID string, limit int) ([]model.NoteRevision, error) {
	return listNoteRevisions(ctx, s.reader, noteID, limit)
}

func (s *SQLStore) GetNoteRevision(ctx context.Context, noteID, revID string) (*model.NoteRevision, error) {
	return getNoteRevision(ctx, s.reader, noteID, revID)
}

func (s *SQLStore) GetLatestNoteRevision(ctx context.Context, noteID string) (*model.NoteRevision, error) {
	return getLatestNoteRevision(ctx, s.reader, noteID)
}

func (s *SQLStore) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error) {
	return listWhiteboards(ctx, s.reader, includeDeleted, includeEmbedded)
}

func (s *SQLStore) ListWhiteboardSummaries(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error) {
	return listWhiteboardSummaries(ctx, s.reader, includeDeleted, includeEmbedded)
}

func (s *SQLStore) GetWhiteboard(ctx context.Context, id string) (*model.Whiteboard, error) {
	return getWhiteboard(ctx, s.reader, id)
}

// --- Transaction implementation ---

type sqlTx struct {
	tx             *sql.Tx
	store          *SQLStore
	captureOutbox  bool
	suppressOutbox bool
	enqueuedCount  int
}

func queryStringIDs(ctx context.Context, q queryable, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func queryStringPairs(ctx context.Context, q queryable, query string, args ...any) ([][2]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out = append(out, [2]string{a, b})
	}
	return out, rows.Err()
}

func (t *sqlTx) ListFolders(ctx context.Context) ([]model.Folder, error) {
	return listFolders(ctx, t.tx)
}

func (t *sqlTx) GetFolder(ctx context.Context, id string) (*model.Folder, error) {
	return getFolder(ctx, t.tx, id)
}

func (t *sqlTx) UpsertFolder(ctx context.Context, f model.Folder) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO folders (id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			parent_id  = excluded.parent_id,
			name       = excluded.name,
			icon       = excluded.icon,
			sort_order = excluded.sort_order,
			updated_at = excluded.updated_at,
			hidden_at  = excluded.hidden_at,
			deleted_at = excluded.deleted_at
	`, f.ID, strPtrArg(f.ParentID), f.Name, f.Icon, f.SortOrder, f.CreatedAt, f.UpdatedAt, int64PtrArg(f.HiddenAt), int64PtrArg(f.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityFolder, f.ID, SyncOpUpsert, f)
}

func (t *sqlTx) DeleteFolderRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM folders WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityFolder, id, SyncOpTombstone, nil)
}

func (t *sqlTx) ReparentActiveChildFolders(ctx context.Context, oldParentID string, newParentID *string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM folders WHERE parent_id = ? AND deleted_at IS NULL`, oldParentID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE folders
		SET parent_id = ?, updated_at = ?
		WHERE parent_id = ? AND deleted_at IS NULL
	`, strPtrArg(newParentID), nowMs, oldParentID); err != nil {
		return err
	}
	for _, id := range affected {
		f, err := getFolder(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if f != nil {
			if err := t.recordOutbox(ctx, SyncEntityFolder, f.ID, SyncOpUpsert, *f); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTx) ReparentActiveNotesInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM notes WHERE folder_id = ? AND deleted_at IS NULL`, oldFolderID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE notes
		SET folder_id = ?, updated_at = ?
		WHERE folder_id = ? AND deleted_at IS NULL
	`, strPtrArg(newFolderID), nowMs, oldFolderID); err != nil {
		return err
	}
	for _, id := range affected {
		n, err := getNote(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if n != nil {
			if err := t.recordOutbox(ctx, SyncEntityNote, n.ID, SyncOpUpsert, *n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTx) ListDatabases(ctx context.Context) ([]model.Database, error) {
	return listDatabases(ctx, t.tx)
}

func (t *sqlTx) GetDatabase(ctx context.Context, id string) (*model.Database, error) {
	return getDatabase(ctx, t.tx, id)
}

func (t *sqlTx) UpsertDatabase(ctx context.Context, d model.Database) error {
	sysJSON := strings.TrimSpace(d.SystemPropsJSON)
	if sysJSON == "" {
		sysJSON = `{"content":true,"edited":true,"created":false}`
	}
	d.SystemPropsJSON = sysJSON
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO databases (id, folder_id, name, icon, description, system_props_json, sort_order, created_at, updated_at, hidden_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id         = excluded.folder_id,
			name              = excluded.name,
			icon              = excluded.icon,
			description       = excluded.description,
			system_props_json = excluded.system_props_json,
			sort_order        = excluded.sort_order,
			updated_at        = excluded.updated_at,
			hidden_at         = excluded.hidden_at,
			deleted_at        = excluded.deleted_at
	`, d.ID, strPtrArg(d.FolderID), d.Name, d.Icon, d.Description, sysJSON, d.SortOrder, d.CreatedAt, d.UpdatedAt, int64PtrArg(d.HiddenAt), int64PtrArg(d.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityDatabase, d.ID, SyncOpUpsert, d)
}

func (t *sqlTx) DeleteDatabaseRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM databases WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityDatabase, id, SyncOpTombstone, nil)
}

func (t *sqlTx) ReparentActiveDatabasesInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM databases WHERE folder_id = ? AND deleted_at IS NULL`, oldFolderID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE databases
		SET folder_id = ?, updated_at = ?
		WHERE folder_id = ? AND deleted_at IS NULL
	`, strPtrArg(newFolderID), nowMs, oldFolderID); err != nil {
		return err
	}
	for _, id := range affected {
		d, err := getDatabase(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if d != nil {
			if err := t.recordOutbox(ctx, SyncEntityDatabase, d.ID, SyncOpUpsert, *d); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTx) ListPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error) {
	return listPropertyDefs(ctx, t.tx)
}

func (t *sqlTx) GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error) {
	return getPropertyDef(ctx, t.tx, id)
}

func (t *sqlTx) UpsertPropertyDef(ctx context.Context, p model.PropertyDefinition) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO property_definitions (id, database_id, name, type, config_json, sort_order, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			database_id = excluded.database_id,
			name        = excluded.name,
			type        = excluded.type,
			config_json = excluded.config_json,
			sort_order  = excluded.sort_order,
			updated_at  = excluded.updated_at,
			deleted_at  = excluded.deleted_at
	`, p.ID, strPtrArg(p.DatabaseID), p.Name, p.Type, p.ConfigJSON, p.SortOrder, p.CreatedAt, p.UpdatedAt, int64PtrArg(p.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityPropertyDef, p.ID, SyncOpUpsert, p)
}

func (t *sqlTx) DeletePropertyDefRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM property_definitions WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityPropertyDef, id, SyncOpTombstone, nil)
}

func (t *sqlTx) DeleteNotePropertyValuesByProp(ctx context.Context, propID string) error {
	var pairs [][2]string
	if t.capturing() {
		var err error
		pairs, err = queryStringPairs(ctx, t.tx, `SELECT note_id, property_id FROM note_property_values WHERE property_id = ?`, propID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_property_values WHERE property_id = ?`, propID); err != nil {
		return err
	}
	for _, p := range pairs {
		if err := t.recordOutbox(ctx, SyncEntityNotePropVal, NotePropValSyncID(p[0], p[1]), SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) ListViews(ctx context.Context) ([]model.View, error) {
	return listViews(ctx, t.tx)
}

func (t *sqlTx) GetView(ctx context.Context, id string) (*model.View, error) {
	return getView(ctx, t.tx, id)
}

func (t *sqlTx) UpsertView(ctx context.Context, v model.View) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO views (id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			database_id        = excluded.database_id,
			name               = excluded.name,
			view_type          = excluded.view_type,
			filter_json        = excluded.filter_json,
			sort_json          = excluded.sort_json,
			visible_props_json = excluded.visible_props_json,
			sort_order         = excluded.sort_order,
			updated_at         = excluded.updated_at,
			deleted_at         = excluded.deleted_at
	`, v.ID, strPtrArg(v.DatabaseID), v.Name, v.ViewType, v.FilterJSON, v.SortJSON, v.VisiblePropsJSON, v.SortOrder, v.CreatedAt, v.UpdatedAt, int64PtrArg(v.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityView, v.ID, SyncOpUpsert, v)
}

func (t *sqlTx) DeleteViewRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM views WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityView, id, SyncOpTombstone, nil)
}

func (t *sqlTx) GetNote(ctx context.Context, id string) (*model.Note, error) {
	return getNote(ctx, t.tx, id)
}

func (t *sqlTx) UpsertNote(ctx context.Context, n model.Note) error {
	contentStr := string(n.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	n.ContentJSON = json.RawMessage(contentStr)
	pinnedInt := 0
	if n.Pinned {
		pinnedInt = 1
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO notes (id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, hidden_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id       = excluded.folder_id,
			database_id     = excluded.database_id,
			title           = excluded.title,
			content_json    = excluded.content_json,
			plain_text      = excluded.plain_text,
			excerpt         = excluded.excerpt,
			cover_blob_hash = excluded.cover_blob_hash,
			pinned          = excluded.pinned,
			updated_at      = excluded.updated_at,
			hidden_at       = excluded.hidden_at,
			deleted_at      = excluded.deleted_at
	`, n.ID, strPtrArg(n.FolderID), strPtrArg(n.DatabaseID), n.Title, contentStr, n.PlainText, n.Excerpt, n.CoverBlobHash, pinnedInt, n.CreatedAt, n.UpdatedAt, int64PtrArg(n.HiddenAt), int64PtrArg(n.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNote, n.ID, SyncOpUpsert, n)
}

func (t *sqlTx) DeleteNoteRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ? OR target_note_id = ?`, id, id); err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_revisions WHERE note_id = ?`, id); err != nil {
		return err
	}
	if err := t.DeleteCommentThreadsByNote(ctx, id); err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM notes WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNote, id, SyncOpTombstone, nil)
}

func (t *sqlTx) DeleteNotePropertyValuesByNote(ctx context.Context, noteID string) error {
	var pairs [][2]string
	if t.capturing() {
		var err error
		pairs, err = queryStringPairs(ctx, t.tx, `SELECT note_id, property_id FROM note_property_values WHERE note_id = ?`, noteID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_property_values WHERE note_id = ?`, noteID); err != nil {
		return err
	}
	for _, p := range pairs {
		if err := t.recordOutbox(ctx, SyncEntityNotePropVal, NotePropValSyncID(p[0], p[1]), SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) GetNotePropertyValue(ctx context.Context, noteID, propID string) (*model.NotePropertyValue, error) {
	var (
		v     model.NotePropertyValue
		delAt sql.NullInt64
	)
	err := t.tx.QueryRowContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		WHERE note_id = ? AND property_id = ?
	`, noteID, propID).Scan(&v.NoteID, &v.PropertyID, &v.ValueType, &v.ValueJSON, &v.UpdatedAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.DeletedAt = nullInt64Ptr(delAt)
	return &v, nil
}

func (t *sqlTx) UpsertNotePropertyValue(ctx context.Context, v model.NotePropertyValue) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO note_property_values (note_id, property_id, value_type, value_json, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (note_id, property_id) DO UPDATE SET
			value_type = excluded.value_type,
			value_json = excluded.value_json,
			updated_at = excluded.updated_at,
			deleted_at = excluded.deleted_at
	`, v.NoteID, v.PropertyID, v.ValueType, v.ValueJSON, v.UpdatedAt, int64PtrArg(v.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNotePropVal, NotePropValSyncID(v.NoteID, v.PropertyID), SyncOpUpsert, v)
}

func (t *sqlTx) DeleteNotePropertyValueRow(ctx context.Context, noteID, propID string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_property_values WHERE note_id = ? AND property_id = ?`, noteID, propID); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNotePropVal, NotePropValSyncID(noteID, propID), SyncOpTombstone, nil)
}

func (t *sqlTx) GetBlob(ctx context.Context, sha256 string) (*model.Blob, error) {
	return getBlob(ctx, t.tx, sha256)
}

func (t *sqlTx) UpsertBlob(ctx context.Context, b model.Blob) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO blobs (sha256, object_key, size_bytes, mime_type, width, height, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sha256) DO UPDATE SET
			object_key = excluded.object_key,
			size_bytes = excluded.size_bytes,
			mime_type  = excluded.mime_type,
			width      = COALESCE(excluded.width, blobs.width),
			height     = COALESCE(excluded.height, blobs.height)
	`, b.SHA256, b.ObjectKey, b.SizeBytes, b.MimeType, intPtrArg(b.Width), intPtrArg(b.Height), b.CreatedAt)
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityBlob, b.SHA256, SyncOpUpsert, b)
}

func (t *sqlTx) ListTemplates(ctx context.Context) ([]model.Template, error) {
	return listTemplates(ctx, t.tx)
}

func (t *sqlTx) GetTemplate(ctx context.Context, id string) (*model.Template, error) {
	return getTemplate(ctx, t.tx, id)
}

func (t *sqlTx) UpsertTemplate(ctx context.Context, tpl model.Template) error {
	contentStr := string(tpl.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	tpl.ContentJSON = json.RawMessage(contentStr)
	tags := tpl.Tags
	if tags == nil {
		tags = []string{}
	}
	tpl.Tags = tags
	tagsRaw, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	props := tpl.Properties
	if props == nil {
		props = map[string]model.TemplatePropertyDraft{}
	}
	tpl.Properties = props
	propsRaw, err := json.Marshal(props)
	if err != nil {
		return err
	}
	scope := tpl.Scope
	if scope == "" {
		if tpl.DatabaseID != nil && strings.TrimSpace(*tpl.DatabaseID) != "" {
			scope = "database"
		} else {
			scope = "any"
		}
	}
	tpl.Scope = scope
	isDefaultInt := 0
	if tpl.IsDefault {
		isDefaultInt = 1
	}
	_, err = t.tx.ExecContext(ctx, `
		INSERT INTO templates (id, database_id, is_default, name, icon, description, scope, title_pattern, content_json, tags_json, properties_json, sort_order, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			database_id     = excluded.database_id,
			is_default      = excluded.is_default,
			name            = excluded.name,
			icon            = excluded.icon,
			description     = excluded.description,
			scope           = excluded.scope,
			title_pattern   = excluded.title_pattern,
			content_json    = excluded.content_json,
			tags_json       = excluded.tags_json,
			properties_json = excluded.properties_json,
			sort_order      = excluded.sort_order,
			updated_at      = excluded.updated_at,
			deleted_at      = excluded.deleted_at
	`, tpl.ID, strPtrArg(tpl.DatabaseID), isDefaultInt, tpl.Name, tpl.Icon, tpl.Description, scope, tpl.TitlePattern, contentStr, string(tagsRaw), string(propsRaw), tpl.SortOrder, tpl.CreatedAt, tpl.UpdatedAt, int64PtrArg(tpl.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityTemplate, tpl.ID, SyncOpUpsert, tpl)
}

func (t *sqlTx) ClearDefaultTemplateForDatabase(ctx context.Context, databaseID, exceptTemplateID string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM templates WHERE database_id = ? AND is_default != 0 AND id != ?`, databaseID, exceptTemplateID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE templates
		SET is_default = 0, updated_at = ?
		WHERE database_id = ? AND is_default != 0 AND id != ?
	`, nowMs, databaseID, exceptTemplateID); err != nil {
		return err
	}
	for _, id := range affected {
		tpl, err := getTemplate(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if tpl != nil {
			if err := t.recordOutbox(ctx, SyncEntityTemplate, tpl.ID, SyncOpUpsert, *tpl); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTx) DeleteTemplateRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM templates WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityTemplate, id, SyncOpTombstone, nil)
}

func (t *sqlTx) DeleteTemplatesByDatabase(ctx context.Context, databaseID string) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM templates WHERE database_id = ?`, databaseID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM templates WHERE database_id = ?`, databaseID); err != nil {
		return err
	}
	for _, id := range affected {
		if err := t.recordOutbox(ctx, SyncEntityTemplate, id, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) ReplaceNoteLinks(ctx context.Context, sourceNoteID string, links []model.NoteLink) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ?`, sourceNoteID); err != nil {
		return err
	}
	if len(links) == 0 {
		return nil
	}
	type linkKey struct {
		targetID string
		heading  string
	}
	seen := make(map[linkKey]struct{}, len(links))
	for _, l := range links {
		targetID := strings.TrimSpace(l.TargetNoteID)
		if targetID == "" || targetID == sourceNoteID {
			continue
		}
		heading := strings.TrimSpace(l.Heading)
		key := linkKey{targetID: targetID, heading: heading}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if _, err := t.tx.ExecContext(ctx, `
			INSERT INTO note_links (source_note_id, target_note_id, heading, context, created_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (source_note_id, target_note_id, heading) DO UPDATE SET
				context    = excluded.context,
				created_at = excluded.created_at
		`, sourceNoteID, targetID, heading, l.Context, l.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) DeleteNoteLinksByNote(ctx context.Context, noteID string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ? OR target_note_id = ?`, noteID, noteID)
	return err
}

func (t *sqlTx) GetLatestNoteRevision(ctx context.Context, noteID string) (*model.NoteRevision, error) {
	return getLatestNoteRevision(ctx, t.tx, noteID)
}

func (t *sqlTx) InsertNoteRevision(ctx context.Context, rev model.NoteRevision) error {
	contentStr := string(rev.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	reason := strings.TrimSpace(rev.Reason)
	if reason == "" {
		reason = "auto"
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO note_revisions (id, note_id, title, content_json, plain_text, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, rev.ID, rev.NoteID, rev.Title, contentStr, rev.PlainText, reason, rev.CreatedAt)
	return err
}

func (t *sqlTx) PruneNoteRevisions(ctx context.Context, noteID string, keep int) error {
	if keep <= 0 {
		return nil
	}
	_, err := t.tx.ExecContext(ctx, `
		DELETE FROM note_revisions
		WHERE note_id = ?
		  AND id NOT IN (
		      SELECT id FROM note_revisions
		      WHERE note_id = ?
		      ORDER BY created_at DESC, id DESC
		      LIMIT ?
		  )
	`, noteID, noteID, keep)
	return err
}

func (t *sqlTx) DeleteNoteRevisionsByNote(ctx context.Context, noteID string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM note_revisions WHERE note_id = ?`, noteID)
	return err
}

func (t *sqlTx) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error) {
	return listWhiteboards(ctx, t.tx, includeDeleted, includeEmbedded)
}

func (t *sqlTx) GetWhiteboard(ctx context.Context, id string) (*model.Whiteboard, error) {
	return getWhiteboard(ctx, t.tx, id)
}

func (t *sqlTx) UpsertWhiteboard(ctx context.Context, wb model.Whiteboard) error {
	sceneStr := strings.TrimSpace(string(wb.SceneJSON))
	if sceneStr == "" {
		sceneStr = model.DefaultWhiteboardSceneJSON
	}
	wb.SceneJSON = json.RawMessage(sceneStr)
	pinnedInt := 0
	if wb.Pinned {
		pinnedInt = 1
	}
	embeddedInt := 0
	if wb.IsEmbedded {
		embeddedInt = 1
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO whiteboards (id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, created_at, updated_at, hidden_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id     = excluded.folder_id,
			title         = excluded.title,
			scene_json    = excluded.scene_json,
			thumbnail_svg = excluded.thumbnail_svg,
			pinned        = excluded.pinned,
			is_embedded   = excluded.is_embedded,
			updated_at    = excluded.updated_at,
			hidden_at     = excluded.hidden_at,
			deleted_at    = excluded.deleted_at
	`, wb.ID, strPtrArg(wb.FolderID), wb.Title, sceneStr, wb.ThumbnailSVG, pinnedInt, embeddedInt, wb.CreatedAt, wb.UpdatedAt, int64PtrArg(wb.HiddenAt), int64PtrArg(wb.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, wb)
}

func (t *sqlTx) DeleteWhiteboardRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM whiteboards WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityWhiteboard, id, SyncOpTombstone, nil)
}

func (t *sqlTx) ReparentActiveWhiteboardsInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM whiteboards WHERE folder_id = ? AND deleted_at IS NULL`, oldFolderID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE whiteboards
		SET folder_id = ?, updated_at = ?
		WHERE folder_id = ? AND deleted_at IS NULL
	`, strPtrArg(newFolderID), nowMs, oldFolderID); err != nil {
		return err
	}
	for _, id := range affected {
		wb, err := getWhiteboard(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if wb != nil {
			if err := t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, *wb); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTx) ClearWhiteboardsFolder(ctx context.Context, oldFolderID string, nowMs int64) error {
	var affected []string
	if t.capturing() {
		var err error
		affected, err = queryStringIDs(ctx, t.tx, `SELECT id FROM whiteboards WHERE folder_id = ?`, oldFolderID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		UPDATE whiteboards
		SET folder_id = NULL, updated_at = ?
		WHERE folder_id = ?
	`, nowMs, oldFolderID); err != nil {
		return err
	}
	for _, id := range affected {
		wb, err := getWhiteboard(ctx, t.tx, id)
		if err != nil {
			return err
		}
		if wb != nil {
			if err := t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, *wb); err != nil {
				return err
			}
		}
	}
	return nil
}

func listNoteRevisions(ctx context.Context, q queryable, noteID string, limit int) ([]model.NoteRevision, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := q.QueryContext(ctx, `
		SELECT id, note_id, title, content_json, plain_text, reason, created_at
		FROM note_revisions
		WHERE note_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, noteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.NoteRevision
	for rows.Next() {
		var (
			r          model.NoteRevision
			contentStr string
		)
		if err := rows.Scan(&r.ID, &r.NoteID, &r.Title, &contentStr, &r.PlainText, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.ContentJSON = json.RawMessage(contentStr)
		out = append(out, r)
	}
	return out, rows.Err()
}

func getNoteRevision(ctx context.Context, q queryable, noteID, revID string) (*model.NoteRevision, error) {
	var (
		r          model.NoteRevision
		contentStr string
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, note_id, title, content_json, plain_text, reason, created_at
		FROM note_revisions
		WHERE note_id = ? AND id = ?
	`, noteID, revID).Scan(&r.ID, &r.NoteID, &r.Title, &contentStr, &r.PlainText, &r.Reason, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.ContentJSON = json.RawMessage(contentStr)
	return &r, nil
}

func getLatestNoteRevision(ctx context.Context, q queryable, noteID string) (*model.NoteRevision, error) {
	var (
		r          model.NoteRevision
		contentStr string
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, note_id, title, content_json, plain_text, reason, created_at
		FROM note_revisions
		WHERE note_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, noteID).Scan(&r.ID, &r.NoteID, &r.Title, &contentStr, &r.PlainText, &r.Reason, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.ContentJSON = json.RawMessage(contentStr)
	return &r, nil
}

func scanNoteLinks(rows *sql.Rows) ([]model.NoteLink, error) {
	var out []model.NoteLink
	for rows.Next() {
		var l model.NoteLink
		if err := rows.Scan(&l.SourceNoteID, &l.TargetNoteID, &l.Heading, &l.Context, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- Shared query helpers ---

func listFolders(ctx context.Context, q queryable) ([]model.Folder, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at
		FROM folders
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Folder
	for rows.Next() {
		var (
			f        model.Folder
			parentID sql.NullString
			hidAt    sql.NullInt64
			delAt    sql.NullInt64
		)
		if err := rows.Scan(&f.ID, &parentID, &f.Name, &f.Icon, &f.SortOrder, &f.CreatedAt, &f.UpdatedAt, &hidAt, &delAt); err != nil {
			return nil, err
		}
		f.ParentID = nullStrPtr(parentID)
		f.HiddenAt = nullInt64Ptr(hidAt)
		f.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, f)
	}
	return out, rows.Err()
}

func getFolder(ctx context.Context, q queryable, id string) (*model.Folder, error) {
	var (
		f        model.Folder
		parentID sql.NullString
		hidAt    sql.NullInt64
		delAt    sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_at, hidden_at, deleted_at
		FROM folders
		WHERE id = ?
	`, id).Scan(&f.ID, &parentID, &f.Name, &f.Icon, &f.SortOrder, &f.CreatedAt, &f.UpdatedAt, &hidAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f.ParentID = nullStrPtr(parentID)
	f.HiddenAt = nullInt64Ptr(hidAt)
	f.DeletedAt = nullInt64Ptr(delAt)
	return &f, nil
}

func listDatabases(ctx context.Context, q queryable) ([]model.Database, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, folder_id, name, icon, description, system_props_json, sort_order, created_at, updated_at, hidden_at, deleted_at
		FROM databases
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Database
	for rows.Next() {
		var (
			d        model.Database
			folderID sql.NullString
			sysJSON  sql.NullString
			hidAt    sql.NullInt64
			delAt    sql.NullInt64
		)
		if err := rows.Scan(&d.ID, &folderID, &d.Name, &d.Icon, &d.Description, &sysJSON, &d.SortOrder, &d.CreatedAt, &d.UpdatedAt, &hidAt, &delAt); err != nil {
			return nil, err
		}
		d.FolderID = nullStrPtr(folderID)
		if sysJSON.Valid {
			d.SystemPropsJSON = sysJSON.String
		}
		d.HiddenAt = nullInt64Ptr(hidAt)
		d.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, d)
	}
	return out, rows.Err()
}

func getDatabase(ctx context.Context, q queryable, id string) (*model.Database, error) {
	var (
		d        model.Database
		folderID sql.NullString
		sysJSON  sql.NullString
		hidAt    sql.NullInt64
		delAt    sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, folder_id, name, icon, description, system_props_json, sort_order, created_at, updated_at, hidden_at, deleted_at
		FROM databases
		WHERE id = ?
	`, id).Scan(&d.ID, &folderID, &d.Name, &d.Icon, &d.Description, &sysJSON, &d.SortOrder, &d.CreatedAt, &d.UpdatedAt, &hidAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.FolderID = nullStrPtr(folderID)
	if sysJSON.Valid {
		d.SystemPropsJSON = sysJSON.String
	}
	d.HiddenAt = nullInt64Ptr(hidAt)
	d.DeletedAt = nullInt64Ptr(delAt)
	return &d, nil
}

func listPropertyDefs(ctx context.Context, q queryable) ([]model.PropertyDefinition, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, database_id, name, type, config_json, sort_order, created_at, updated_at, deleted_at
		FROM property_definitions
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PropertyDefinition
	for rows.Next() {
		var (
			p     model.PropertyDefinition
			dbID  sql.NullString
			delAt sql.NullInt64
		)
		if err := rows.Scan(&p.ID, &dbID, &p.Name, &p.Type, &p.ConfigJSON, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		p.DatabaseID = nullStrPtr(dbID)
		p.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

func getPropertyDef(ctx context.Context, q queryable, id string) (*model.PropertyDefinition, error) {
	var (
		p     model.PropertyDefinition
		dbID  sql.NullString
		delAt sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, database_id, name, type, config_json, sort_order, created_at, updated_at, deleted_at
		FROM property_definitions
		WHERE id = ?
	`, id).Scan(&p.ID, &dbID, &p.Name, &p.Type, &p.ConfigJSON, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.DatabaseID = nullStrPtr(dbID)
	p.DeletedAt = nullInt64Ptr(delAt)
	return &p, nil
}

func listViews(ctx context.Context, q queryable) ([]model.View, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_at, deleted_at
		FROM views
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.View
	for rows.Next() {
		var (
			v     model.View
			dbID  sql.NullString
			delAt sql.NullInt64
		)
		if err := rows.Scan(&v.ID, &dbID, &v.Name, &v.ViewType, &v.FilterJSON, &v.SortJSON, &v.VisiblePropsJSON, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		v.DatabaseID = nullStrPtr(dbID)
		v.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, v)
	}
	return out, rows.Err()
}

func getView(ctx context.Context, q queryable, id string) (*model.View, error) {
	var (
		v     model.View
		dbID  sql.NullString
		delAt sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_at, deleted_at
		FROM views
		WHERE id = ?
	`, id).Scan(&v.ID, &dbID, &v.Name, &v.ViewType, &v.FilterJSON, &v.SortJSON, &v.VisiblePropsJSON, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt, &delAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.DatabaseID = nullStrPtr(dbID)
	v.DeletedAt = nullInt64Ptr(delAt)
	return &v, nil
}

func listNotes(ctx context.Context, q queryable) ([]model.Note, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		ORDER BY updated_at DESC, id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Note
	for rows.Next() {
		n, err := scanNoteRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func listNotesMetadata(ctx context.Context, q queryable) ([]model.Note, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, folder_id, database_id, title, excerpt, cover_blob_hash, pinned, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		ORDER BY updated_at DESC, id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Note
	for rows.Next() {
		var (
			n          model.Note
			folderID   sql.NullString
			databaseID sql.NullString
			pinnedInt  int
			hidAt      sql.NullInt64
			delAt      sql.NullInt64
		)
		if err := rows.Scan(
			&n.ID, &folderID, &databaseID, &n.Title, &n.Excerpt,
			&n.CoverBlobHash, &pinnedInt, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
		); err != nil {
			return nil, err
		}
		n.FolderID = nullStrPtr(folderID)
		n.DatabaseID = nullStrPtr(databaseID)
		n.Pinned = pinnedInt != 0
		n.HiddenAt = nullInt64Ptr(hidAt)
		n.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, n)
	}
	return out, rows.Err()
}

func getNote(ctx context.Context, q queryable, id string) (*model.Note, error) {
	var (
		n          model.Note
		folderID   sql.NullString
		databaseID sql.NullString
		contentStr string
		pinnedInt  int
		hidAt      sql.NullInt64
		delAt      sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		WHERE id = ?
	`, id).Scan(
		&n.ID, &folderID, &databaseID, &n.Title, &contentStr, &n.PlainText, &n.Excerpt,
		&n.CoverBlobHash, &pinnedInt, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	n.FolderID = nullStrPtr(folderID)
	n.DatabaseID = nullStrPtr(databaseID)
	n.ContentJSON = json.RawMessage(contentStr)
	n.Pinned = model.FlexBool(pinnedInt != 0)
	n.HiddenAt = nullInt64Ptr(hidAt)
	n.DeletedAt = nullInt64Ptr(delAt)
	return &n, nil
}

func scanNoteRow(rows *sql.Rows) (model.Note, error) {
	var (
		n          model.Note
		folderID   sql.NullString
		databaseID sql.NullString
		contentStr string
		pinnedInt  int
		hidAt      sql.NullInt64
		delAt      sql.NullInt64
	)
	if err := rows.Scan(
		&n.ID, &folderID, &databaseID, &n.Title, &contentStr, &n.PlainText, &n.Excerpt,
		&n.CoverBlobHash, &pinnedInt, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
	); err != nil {
		return model.Note{}, err
	}
	n.FolderID = nullStrPtr(folderID)
	n.DatabaseID = nullStrPtr(databaseID)
	n.ContentJSON = json.RawMessage(contentStr)
	n.Pinned = model.FlexBool(pinnedInt != 0)
	n.HiddenAt = nullInt64Ptr(hidAt)
	n.DeletedAt = nullInt64Ptr(delAt)
	return n, nil
}

func listNotePropertyValues(ctx context.Context, q queryable) ([]model.NotePropertyValue, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		ORDER BY note_id ASC, property_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotePropertyValues(rows)
}

func scanNotePropertyValues(rows *sql.Rows) ([]model.NotePropertyValue, error) {
	var out []model.NotePropertyValue
	for rows.Next() {
		var (
			v     model.NotePropertyValue
			delAt sql.NullInt64
		)
		if err := rows.Scan(&v.NoteID, &v.PropertyID, &v.ValueType, &v.ValueJSON, &v.UpdatedAt, &delAt); err != nil {
			return nil, err
		}
		v.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, v)
	}
	return out, rows.Err()
}

func getBlob(ctx context.Context, q queryable, sha256 string) (*model.Blob, error) {
	var (
		b model.Blob
		w sql.NullInt64
		h sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT sha256, object_key, size_bytes, mime_type, width, height, created_at
		FROM blobs
		WHERE sha256 = ?
	`, sha256).Scan(&b.SHA256, &b.ObjectKey, &b.SizeBytes, &b.MimeType, &w, &h, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.Width = nullIntPtr(w)
	b.Height = nullIntPtr(h)
	return &b, nil
}

func listTemplates(ctx context.Context, q queryable) ([]model.Template, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, database_id, is_default, name, icon, description, scope, title_pattern, content_json, tags_json, properties_json, sort_order, created_at, updated_at, deleted_at
		FROM templates
		ORDER BY sort_order ASC, created_at ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Template
	for rows.Next() {
		tpl, err := scanTemplateRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tpl)
	}
	return out, rows.Err()
}

func getTemplate(ctx context.Context, q queryable, id string) (*model.Template, error) {
	var (
		tpl          model.Template
		dbID         sql.NullString
		isDefaultInt int
		contentStr   string
		tagsStr      string
		propsStr     string
		delAt        sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, database_id, is_default, name, icon, description, scope, title_pattern, content_json, tags_json, properties_json, sort_order, created_at, updated_at, deleted_at
		FROM templates
		WHERE id = ?
	`, id).Scan(
		&tpl.ID, &dbID, &isDefaultInt, &tpl.Name, &tpl.Icon, &tpl.Description, &tpl.Scope, &tpl.TitlePattern,
		&contentStr, &tagsStr, &propsStr, &tpl.SortOrder, &tpl.CreatedAt, &tpl.UpdatedAt, &delAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hydrateTemplateFields(&tpl, dbID, isDefaultInt, contentStr, tagsStr, propsStr, delAt)
	return &tpl, nil
}

func scanTemplateRow(rows *sql.Rows) (model.Template, error) {
	var (
		tpl          model.Template
		dbID         sql.NullString
		isDefaultInt int
		contentStr   string
		tagsStr      string
		propsStr     string
		delAt        sql.NullInt64
	)
	if err := rows.Scan(
		&tpl.ID, &dbID, &isDefaultInt, &tpl.Name, &tpl.Icon, &tpl.Description, &tpl.Scope, &tpl.TitlePattern,
		&contentStr, &tagsStr, &propsStr, &tpl.SortOrder, &tpl.CreatedAt, &tpl.UpdatedAt, &delAt,
	); err != nil {
		return model.Template{}, err
	}
	hydrateTemplateFields(&tpl, dbID, isDefaultInt, contentStr, tagsStr, propsStr, delAt)
	return tpl, nil
}

func hydrateTemplateFields(tpl *model.Template, dbID sql.NullString, isDefaultInt int, contentStr, tagsStr, propsStr string, delAt sql.NullInt64) {
	tpl.DatabaseID = nullStrPtr(dbID)
	tpl.IsDefault = isDefaultInt != 0
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	tpl.ContentJSON = json.RawMessage(contentStr)
	if tpl.Scope == "" {
		if tpl.DatabaseID != nil && strings.TrimSpace(*tpl.DatabaseID) != "" {
			tpl.Scope = "database"
		} else {
			tpl.Scope = "any"
		}
	}
	var tags []string
	if tagsStr != "" {
		_ = json.Unmarshal([]byte(tagsStr), &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	tpl.Tags = tags

	props := make(map[string]model.TemplatePropertyDraft)
	if propsStr != "" {
		_ = json.Unmarshal([]byte(propsStr), &props)
	}
	if props == nil {
		props = make(map[string]model.TemplatePropertyDraft)
	}
	tpl.Properties = props
	tpl.DeletedAt = nullInt64Ptr(delAt)
}

func buildWhiteboardWhere(includeDeleted, includeEmbedded bool) string {
	var clauses []string
	if !includeDeleted {
		clauses = append(clauses, "deleted_at IS NULL")
	}
	if !includeEmbedded {
		clauses = append(clauses, "is_embedded = 0")
	}
	if len(clauses) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(clauses, " AND ")
}

func listWhiteboards(ctx context.Context, q queryable, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error) {
	query := `
		SELECT id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, created_at, updated_at, hidden_at, deleted_at
		FROM whiteboards
		` + buildWhiteboardWhere(includeDeleted, includeEmbedded) + `
		ORDER BY updated_at DESC, id DESC
	`
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Whiteboard, 0)
	for rows.Next() {
		wb, err := scanWhiteboardRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, wb)
	}
	return out, rows.Err()
}

func listWhiteboardSummaries(ctx context.Context, q queryable, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error) {
	query := `
		SELECT
			id,
			folder_id,
			title,
			thumbnail_svg,
			pinned,
			is_embedded,
			CASE
				WHEN json_valid(scene_json) AND json_type(scene_json, '$.elements') = 'array'
				THEN json_array_length(scene_json, '$.elements')
				ELSE 0
			END AS element_count,
			CASE
				WHEN json_valid(scene_json) AND json_type(scene_json, '$.elements') = 'array'
				THEN COALESCE((
					SELECT json_group_array(trim(json_extract(je.value, '$.noteId')))
					FROM json_each(whiteboards.scene_json, '$.elements') AS je
					WHERE json_extract(je.value, '$.type') = 'noteCard'
					  AND json_type(je.value, '$.noteId') = 'text'
					  AND trim(json_extract(je.value, '$.noteId')) != ''
				), '[]')
				ELSE '[]'
			END AS attached_note_ids_json,
			created_at,
			updated_at,
			hidden_at,
			deleted_at
		FROM whiteboards
		` + buildWhiteboardWhere(includeDeleted, includeEmbedded) + `
		ORDER BY updated_at DESC, id DESC
	`
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.WhiteboardSummary, 0)
	for rows.Next() {
		var (
			s            model.WhiteboardSummary
			folderID     sql.NullString
			pinnedInt    int
			embeddedInt  int
			attachedJSON string
			hidAt        sql.NullInt64
			delAt        sql.NullInt64
		)
		if err := rows.Scan(
			&s.ID, &folderID, &s.Title, &s.ThumbnailSVG,
			&pinnedInt, &embeddedInt, &s.ElementCount, &attachedJSON,
			&s.CreatedAt, &s.UpdatedAt, &hidAt, &delAt,
		); err != nil {
			return nil, err
		}
		s.FolderID = nullStrPtr(folderID)
		s.Pinned = pinnedInt != 0
		s.IsEmbedded = embeddedInt != 0
		s.AttachedNoteIDs = parseAttachedNoteIDsJSON(attachedJSON)
		s.HiddenAt = nullInt64Ptr(hidAt)
		s.Hidden = s.HiddenAt != nil
		s.EffectiveHidden = s.Hidden
		s.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, s)
	}
	return out, rows.Err()
}

func parseAttachedNoteIDsJSON(raw string) []string {
	out := make([]string, 0)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return out
	}
	seen := make(map[string]struct{}, len(ids))
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func getWhiteboard(ctx context.Context, q queryable, id string) (*model.Whiteboard, error) {
	var (
		wb          model.Whiteboard
		folderID    sql.NullString
		sceneStr    string
		pinnedInt   int
		embeddedInt int
		hidAt       sql.NullInt64
		delAt       sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, created_at, updated_at, hidden_at, deleted_at
		FROM whiteboards
		WHERE id = ?
	`, id).Scan(
		&wb.ID, &folderID, &wb.Title, &sceneStr, &wb.ThumbnailSVG,
		&pinnedInt, &embeddedInt, &wb.CreatedAt, &wb.UpdatedAt, &hidAt, &delAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hydrateWhiteboardFields(&wb, folderID, sceneStr, pinnedInt, embeddedInt, hidAt, delAt)
	return &wb, nil
}

func scanWhiteboardRow(rows *sql.Rows) (model.Whiteboard, error) {
	var (
		wb          model.Whiteboard
		folderID    sql.NullString
		sceneStr    string
		pinnedInt   int
		embeddedInt int
		hidAt       sql.NullInt64
		delAt       sql.NullInt64
	)
	if err := rows.Scan(
		&wb.ID, &folderID, &wb.Title, &sceneStr, &wb.ThumbnailSVG,
		&pinnedInt, &embeddedInt, &wb.CreatedAt, &wb.UpdatedAt, &hidAt, &delAt,
	); err != nil {
		return model.Whiteboard{}, err
	}
	hydrateWhiteboardFields(&wb, folderID, sceneStr, pinnedInt, embeddedInt, hidAt, delAt)
	return wb, nil
}

func hydrateWhiteboardFields(wb *model.Whiteboard, folderID sql.NullString, sceneStr string, pinnedInt, embeddedInt int, hidAt, delAt sql.NullInt64) {
	if strings.TrimSpace(sceneStr) == "" {
		sceneStr = model.DefaultWhiteboardSceneJSON
	}
	wb.FolderID = nullStrPtr(folderID)
	wb.SceneJSON = json.RawMessage(sceneStr)
	wb.Pinned = pinnedInt != 0
	wb.IsEmbedded = embeddedInt != 0
	wb.ElementCount = model.CountWhiteboardElements(wb.SceneJSON)
	wb.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(wb.SceneJSON)
	wb.HiddenAt = nullInt64Ptr(hidAt)
	wb.Hidden = wb.HiddenAt != nil
	wb.EffectiveHidden = wb.Hidden
	wb.DeletedAt = nullInt64Ptr(delAt)
}

// --- Null helpers ---

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func nullInt64Ptr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func nullIntPtr(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}

func strPtrArg(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func int64PtrArg(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func intPtrArg(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
