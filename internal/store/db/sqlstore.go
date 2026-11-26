package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

type queryable interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SQLStore implements Store over SQLite (separate writer/reader pools) and PostgreSQL.
type SQLStore struct {
	writer  *sql.DB
	reader  *sql.DB
	dialect Dialect
}

// NewSQLStore constructs a Store from initialized writer/reader *sql.DB pools.
func NewSQLStore(writer, reader *sql.DB, dialect Dialect) *SQLStore {
	if reader == nil {
		reader = writer
	}
	return &SQLStore{
		writer:  writer,
		reader:  reader,
		dialect: dialect,
	}
}

func (s *SQLStore) Dialect() Dialect { return s.dialect }

func (s *SQLStore) Close() error {
	var firstErr error
	if s.reader != nil && s.reader != s.writer {
		if err := s.reader.Close(); err != nil && firstErr == nil {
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
	var one int
	if err := s.reader.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		return fmt.Errorf("db reader ping: %w", err)
	}
	if s.writer != s.reader {
		if err := s.writer.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
			return fmt.Errorf("db writer ping: %w", err)
		}
	}
	return nil
}

func (s *SQLStore) rebind(query string) string {
	return Rebind(s.dialect, query)
}

// Rebind converts '?' placeholders into '$1, $2, ...' for PostgreSQL.
func Rebind(dialect Dialect, query string) string {
	if dialect != DialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(idx))
			idx++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func (s *SQLStore) WithTx(ctx context.Context, fn func(tx Tx) error) error {
	sqlTx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	wrapped := &sqlTxImpl{tx: sqlTx, dialect: s.dialect}
	if err := fn(wrapped); err != nil {
		_ = sqlTx.Rollback()
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func (s *SQLStore) EnsureInstanceMeta(ctx context.Context, nowMs int64) (model.InstanceMeta, error) {
	var meta model.InstanceMeta
	err := s.WithTx(ctx, func(tx Tx) error {
		t := tx.(*sqlTxImpl)
		row := t.tx.QueryRowContext(ctx, t.rebind(`SELECT instance_id, min_available_seq, created_at FROM instance_meta WHERE id = 1`))
		if err := row.Scan(&meta.InstanceID, &meta.MinAvailableSeq, &meta.CreatedAt); err == nil {
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		meta = model.InstanceMeta{
			InstanceID:      model.NewUUIDv7(),
			MinAvailableSeq: 0,
			CreatedAt:       nowMs,
		}
		_, err := t.tx.ExecContext(ctx, t.rebind(`
			INSERT INTO instance_meta (id, instance_id, min_available_seq, created_at)
			VALUES (1, ?, 0, ?)
			ON CONFLICT (id) DO NOTHING
		`), meta.InstanceID, meta.CreatedAt)
		if err != nil {
			return err
		}
		return t.tx.QueryRowContext(ctx, t.rebind(`SELECT instance_id, min_available_seq, created_at FROM instance_meta WHERE id = 1`)).
			Scan(&meta.InstanceID, &meta.MinAvailableSeq, &meta.CreatedAt)
	})
	return meta, err
}

func (s *SQLStore) GetInstanceMeta(ctx context.Context) (model.InstanceMeta, error) {
	var meta model.InstanceMeta
	err := s.reader.QueryRowContext(ctx, s.rebind(`SELECT instance_id, min_available_seq, created_at FROM instance_meta WHERE id = 1`)).
		Scan(&meta.InstanceID, &meta.MinAvailableSeq, &meta.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return meta, ErrNotFound
	}
	return meta, err
}

func (s *SQLStore) GetLatestSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.reader.QueryRowContext(ctx, s.rebind(`SELECT last_seq FROM sync_cursor WHERE id = 1`)).Scan(&seq)
	return seq, err
}

func (s *SQLStore) UpsertDevice(ctx context.Context, dev model.Device) error {
	_, err := s.writer.ExecContext(ctx, s.rebind(`
		INSERT INTO devices (id, name, platform, token_hash, last_pulled_seq, last_seen_at, created_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			platform = excluded.platform,
			last_seen_at = excluded.last_seen_at
	`), dev.ID, dev.Name, dev.Platform, dev.TokenHash, dev.LastPulledSeq, dev.LastSeenAt, dev.CreatedAt, dev.RevokedAt)
	return err
}

func (s *SQLStore) TouchDevicePull(ctx context.Context, deviceID string, seq, nowMs int64) error {
	if deviceID == "" {
		return nil
	}
	_, err := s.writer.ExecContext(ctx, s.rebind(`
		UPDATE devices
		SET last_pulled_seq = CASE WHEN ? > last_pulled_seq THEN ? ELSE last_pulled_seq END,
		    last_seen_at = ?
		WHERE id = ?
	`), seq, seq, nowMs, deviceID)
	return err
}

// --- Bootstrap paginated reads ---

func (s *SQLStore) ListDatabasesPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Database, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT id, name, icon, description, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM databases
		WHERE id > ? AND (deleted_at IS NULL OR deleted_at >= ?)
		ORDER BY id ASC
		LIMIT ?
	`), afterID, tombstoneCutoffMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Database, 0)
	for rows.Next() {
		var d model.Database
		var delAt sql.NullInt64
		var delHLC sql.NullString
		if err := rows.Scan(&d.ID, &d.Name, &d.Icon, &d.Description, &d.SortOrder, &d.CreatedAt, &d.UpdatedHLC, &delAt, &delHLC, &d.ServerSeq); err != nil {
			return nil, err
		}
		d.DeletedAt = nullInt64Ptr(delAt)
		d.DeletedHLC = nullStringPtr(delHLC)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLStore) ListFoldersPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Folder, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM folders
		WHERE id > ? AND (deleted_at IS NULL OR deleted_at >= ?)
		ORDER BY id ASC
		LIMIT ?
	`), afterID, tombstoneCutoffMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFolders(rows)
}

func (s *SQLStore) ListPropertyDefsPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.PropertyDefinition, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT id, database_id, name, type, config_json, sort_order, schema_version, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM property_definitions
		WHERE id > ? AND (deleted_at IS NULL OR deleted_at >= ?)
		ORDER BY id ASC
		LIMIT ?
	`), afterID, tombstoneCutoffMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.PropertyDefinition, 0)
	for rows.Next() {
		var p model.PropertyDefinition
		var dbID, delHLC sql.NullString
		var delAt sql.NullInt64
		if err := rows.Scan(&p.ID, &dbID, &p.Name, &p.Type, &p.ConfigJSON, &p.SortOrder, &p.SchemaVersion, &p.CreatedAt, &p.UpdatedHLC, &delAt, &delHLC, &p.ServerSeq); err != nil {
			return nil, err
		}
		p.DatabaseID = nullStringPtr(dbID)
		p.DeletedAt = nullInt64Ptr(delAt)
		p.DeletedHLC = nullStringPtr(delHLC)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *SQLStore) ListViewsPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.View, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM views
		WHERE id > ? AND (deleted_at IS NULL OR deleted_at >= ?)
		ORDER BY id ASC
		LIMIT ?
	`), afterID, tombstoneCutoffMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.View, 0)
	for rows.Next() {
		var v model.View
		var dbID, delHLC sql.NullString
		var delAt sql.NullInt64
		if err := rows.Scan(&v.ID, &dbID, &v.Name, &v.ViewType, &v.FilterJSON, &v.SortJSON, &v.VisiblePropsJSON, &v.SortOrder, &v.CreatedAt, &v.UpdatedHLC, &delAt, &delHLC, &v.ServerSeq); err != nil {
			return nil, err
		}
		v.DatabaseID = nullStringPtr(dbID)
		v.DeletedAt = nullInt64Ptr(delAt)
		v.DeletedHLC = nullStringPtr(delHLC)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *SQLStore) ListNotesPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Note, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT id, folder_id, database_id, placement_hlc, title, plain_text, excerpt, cover_blob_hash, pinned,
		       created_at, updated_hlc, title_hlc, pinned_hlc, projection_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM notes
		WHERE id > ? AND (deleted_at IS NULL OR deleted_at >= ?)
		ORDER BY id ASC
		LIMIT ?
	`), afterID, tombstoneCutoffMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotes(rows)
}

func (s *SQLStore) ListNotePropertyValuesPage(ctx context.Context, afterNoteID, afterPropID string, tombstoneCutoffMs int64, limit int) ([]model.NotePropertyValue, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if afterNoteID == "" && afterPropID == "" {
		rows, err = s.reader.QueryContext(ctx, s.rebind(`
			SELECT note_id, property_id, value_type, value_json, updated_hlc, deleted_at, server_seq
			FROM note_property_values
			WHERE deleted_at IS NULL OR deleted_at >= ?
			ORDER BY note_id ASC, property_id ASC
			LIMIT ?
		`), tombstoneCutoffMs, limit)
	} else {
		rows, err = s.reader.QueryContext(ctx, s.rebind(`
			SELECT note_id, property_id, value_type, value_json, updated_hlc, deleted_at, server_seq
			FROM note_property_values
			WHERE (note_id > ? OR (note_id = ? AND property_id > ?))
			  AND (deleted_at IS NULL OR deleted_at >= ?)
			ORDER BY note_id ASC, property_id ASC
			LIMIT ?
		`), afterNoteID, afterNoteID, afterPropID, tombstoneCutoffMs, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.NotePropertyValue, 0)
	for rows.Next() {
		var v model.NotePropertyValue
		var delAt sql.NullInt64
		if err := rows.Scan(&v.NoteID, &v.PropertyID, &v.ValueType, &v.ValueJSON, &v.UpdatedHLC, &delAt, &v.ServerSeq); err != nil {
			return nil, err
		}
		v.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, v)
	}
	return out, rows.Err()
}

// --- Incremental Pull ---

func (s *SQLStore) ListSyncEventsSince(ctx context.Context, since int64, limit int) ([]model.SyncEvent, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT server_seq, kind, entity_type, entity_id, hlc, device_id, payload_json, created_at
		FROM sync_events
		WHERE server_seq > ?
		ORDER BY server_seq ASC
		LIMIT ?
	`), since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.SyncEvent, 0)
	for rows.Next() {
		var ev model.SyncEvent
		var payloadStr string
		if err := rows.Scan(&ev.ServerSeq, &ev.Kind, &ev.EntityType, &ev.EntityID, &ev.HLC, &ev.DeviceID, &payloadStr, &ev.CreatedAt); err != nil {
			return nil, err
		}
		ev.Payload = json.RawMessage(payloadStr)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// --- CRDT reads ---

func (s *SQLStore) GetLatestSnapshot(ctx context.Context, noteID string) (*model.NoteSnapshot, error) {
	return getLatestSnapshot(ctx, s.reader, s.dialect, noteID)
}

func (s *SQLStore) ListCRDTUpdatesAfter(ctx context.Context, noteID string, afterSeq int64) ([]model.NoteCRDTUpdate, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT crdt_seq, note_id, op_id, device_id, update_bytes, created_at
		FROM note_crdt_updates
		WHERE note_id = ? AND crdt_seq > ?
		ORDER BY crdt_seq ASC
	`), noteID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.NoteCRDTUpdate, 0)
	for rows.Next() {
		var u model.NoteCRDTUpdate
		if err := rows.Scan(&u.CRDTSeq, &u.NoteID, &u.OpID, &u.DeviceID, &u.UpdateBytes, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- Blob reads & migration helpers ---

func (s *SQLStore) GetBlob(ctx context.Context, sha256 string) (*model.Blob, error) {
	return getBlob(ctx, s.reader, s.dialect, sha256)
}

func (s *SQLStore) GetBlobsByHashes(ctx context.Context, hashes []string) ([]model.Blob, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(hashes))
	args := make([]any, len(hashes))
	for i, h := range hashes {
		placeholders[i] = "?"
		args[i] = h
	}
	q := fmt.Sprintf(`
		SELECT sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at
		FROM blobs
		WHERE sha256 IN (%s)
	`, strings.Join(placeholders, ","))
	rows, err := s.reader.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlobs(rows)
}

func (s *SQLStore) ClearBlobsGCEligible(ctx context.Context, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	placeholders := make([]string, len(hashes))
	args := make([]any, len(hashes))
	for i, h := range hashes {
		placeholders[i] = "?"
		args[i] = h
	}
	q := fmt.Sprintf(`
		UPDATE blobs
		SET gc_eligible_at = NULL
		WHERE sha256 IN (%s) AND state = 'ready'
	`, strings.Join(placeholders, ","))
	_, err := s.writer.ExecContext(ctx, s.rebind(q), args...)
	return err
}

func (s *SQLStore) ListBlobsByStorage(ctx context.Context, storageID, afterSHA string, limit int) ([]model.Blob, error) {
	rows, err := s.reader.QueryContext(ctx, s.rebind(`
		SELECT sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at
		FROM blobs
		WHERE storage_id = ? AND state = 'ready' AND sha256 > ?
		ORDER BY sha256 ASC
		LIMIT ?
	`), storageID, afterSHA, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlobs(rows)
}

func (s *SQLStore) UpdateBlobStorageID(ctx context.Context, sha256, newStorageID string) error {
	_, err := s.writer.ExecContext(ctx, s.rebind(`
		UPDATE blobs SET storage_id = ? WHERE sha256 = ? AND state = 'ready'
	`), newStorageID, sha256)
	return err
}

// --- Transaction implementation ---

type sqlTxImpl struct {
	tx      *sql.Tx
	dialect Dialect
}

func (t *sqlTxImpl) rebind(query string) string {
	return Rebind(t.dialect, query)
}

func (t *sqlTxImpl) NextServerSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		UPDATE sync_cursor SET last_seq = last_seq + 1 WHERE id = 1 RETURNING last_seq
	`)).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("allocate next server_seq: %w", err)
	}
	return seq, nil
}

func (t *sqlTxImpl) GetAppliedOp(ctx context.Context, opID string) (int64, bool, error) {
	var seq int64
	err := t.tx.QueryRowContext(ctx, t.rebind(`SELECT server_seq FROM applied_ops WHERE op_id = ?`), opID).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return seq, true, nil
}

func (t *sqlTxImpl) RecordAppliedOp(ctx context.Context, opID string, serverSeq, createdAt int64) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO applied_ops (op_id, server_seq, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT (op_id) DO NOTHING
	`), opID, serverSeq, createdAt)
	return err
}

func (t *sqlTxImpl) AppendSyncEvent(ctx context.Context, ev model.SyncEvent) error {
	payload := string(ev.Payload)
	if payload == "" {
		payload = "{}"
	}
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO sync_events (server_seq, kind, entity_type, entity_id, hlc, device_id, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`), ev.ServerSeq, ev.Kind, ev.EntityType, ev.EntityID, ev.HLC, ev.DeviceID, payload, ev.CreatedAt)
	return err
}

func (t *sqlTxImpl) GetDatabase(ctx context.Context, id string) (*model.Database, error) {
	var d model.Database
	var delAt sql.NullInt64
	var delHLC sql.NullString
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT id, name, icon, description, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM databases WHERE id = ?
	`), id).Scan(&d.ID, &d.Name, &d.Icon, &d.Description, &d.SortOrder, &d.CreatedAt, &d.UpdatedHLC, &delAt, &delHLC, &d.ServerSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.DeletedAt = nullInt64Ptr(delAt)
	d.DeletedHLC = nullStringPtr(delHLC)
	return &d, nil
}

func (t *sqlTxImpl) UpsertDatabase(ctx context.Context, d model.Database) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO databases (id, name, icon, description, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			icon = excluded.icon,
			description = excluded.description,
			sort_order = excluded.sort_order,
			updated_hlc = excluded.updated_hlc,
			deleted_at = excluded.deleted_at,
			deleted_hlc = excluded.deleted_hlc,
			server_seq = excluded.server_seq
	`), d.ID, d.Name, d.Icon, d.Description, d.SortOrder, d.CreatedAt, d.UpdatedHLC, d.DeletedAt, d.DeletedHLC, d.ServerSeq)
	return err
}

func (t *sqlTxImpl) GetFolder(ctx context.Context, id string) (*model.Folder, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM folders WHERE id = ?
	`), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanFolders(rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}

func (t *sqlTxImpl) UpsertFolder(ctx context.Context, f model.Folder) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO folders (id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			parent_id = excluded.parent_id,
			name = excluded.name,
			icon = excluded.icon,
			sort_order = excluded.sort_order,
			updated_hlc = excluded.updated_hlc,
			parent_hlc = excluded.parent_hlc,
			name_hlc = excluded.name_hlc,
			sort_hlc = excluded.sort_hlc,
			deleted_at = excluded.deleted_at,
			deleted_hlc = excluded.deleted_hlc,
			revived_hlc = excluded.revived_hlc,
			server_seq = excluded.server_seq
	`), f.ID, f.ParentID, f.Name, f.Icon, f.SortOrder, f.CreatedAt, f.UpdatedHLC, f.ParentHLC, f.NameHLC, f.SortHLC, f.DeletedAt, f.DeletedHLC, f.RevivedHLC, f.ServerSeq)
	return err
}

func (t *sqlTxImpl) ListAllFolders(ctx context.Context) ([]model.Folder, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM folders
		ORDER BY id ASC
	`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFolders(rows)
}

func (t *sqlTxImpl) ListExpiredFolders(ctx context.Context, cutoffMs int64) ([]model.Folder, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM folders
		WHERE deleted_at IS NOT NULL AND deleted_at <= ?
		ORDER BY id ASC
	`), cutoffMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFolders(rows)
}

func (t *sqlTxImpl) ListActiveFoldersByParent(ctx context.Context, parentID string) ([]model.Folder, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, parent_id, name, icon, sort_order, created_at, updated_hlc, parent_hlc, name_hlc, sort_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM folders
		WHERE parent_id = ? AND deleted_at IS NULL
		ORDER BY id ASC
	`), parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFolders(rows)
}

func (t *sqlTxImpl) DeleteFolderRow(ctx context.Context, id string) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`DELETE FROM folders WHERE id = ?`), id)
	return err
}

func (t *sqlTxImpl) GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error) {
	var p model.PropertyDefinition
	var dbID, delHLC sql.NullString
	var delAt sql.NullInt64
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT id, database_id, name, type, config_json, sort_order, schema_version, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM property_definitions WHERE id = ?
	`), id).Scan(&p.ID, &dbID, &p.Name, &p.Type, &p.ConfigJSON, &p.SortOrder, &p.SchemaVersion, &p.CreatedAt, &p.UpdatedHLC, &delAt, &delHLC, &p.ServerSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.DatabaseID = nullStringPtr(dbID)
	p.DeletedAt = nullInt64Ptr(delAt)
	p.DeletedHLC = nullStringPtr(delHLC)
	return &p, nil
}

func (t *sqlTxImpl) UpsertPropertyDef(ctx context.Context, p model.PropertyDefinition) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO property_definitions (id, database_id, name, type, config_json, sort_order, schema_version, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			database_id = excluded.database_id,
			name = excluded.name,
			type = excluded.type,
			config_json = excluded.config_json,
			sort_order = excluded.sort_order,
			schema_version = excluded.schema_version,
			updated_hlc = excluded.updated_hlc,
			deleted_at = excluded.deleted_at,
			deleted_hlc = excluded.deleted_hlc,
			server_seq = excluded.server_seq
	`), p.ID, p.DatabaseID, p.Name, p.Type, p.ConfigJSON, p.SortOrder, p.SchemaVersion, p.CreatedAt, p.UpdatedHLC, p.DeletedAt, p.DeletedHLC, p.ServerSeq)
	return err
}

func (t *sqlTxImpl) GetView(ctx context.Context, id string) (*model.View, error) {
	var v model.View
	var dbID, delHLC sql.NullString
	var delAt sql.NullInt64
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq
		FROM views WHERE id = ?
	`), id).Scan(&v.ID, &dbID, &v.Name, &v.ViewType, &v.FilterJSON, &v.SortJSON, &v.VisiblePropsJSON, &v.SortOrder, &v.CreatedAt, &v.UpdatedHLC, &delAt, &delHLC, &v.ServerSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.DatabaseID = nullStringPtr(dbID)
	v.DeletedAt = nullInt64Ptr(delAt)
	v.DeletedHLC = nullStringPtr(delHLC)
	return &v, nil
}

func (t *sqlTxImpl) UpsertView(ctx context.Context, v model.View) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO views (id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_hlc, deleted_at, deleted_hlc, server_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			database_id = excluded.database_id,
			name = excluded.name,
			view_type = excluded.view_type,
			filter_json = excluded.filter_json,
			sort_json = excluded.sort_json,
			visible_props_json = excluded.visible_props_json,
			sort_order = excluded.sort_order,
			updated_hlc = excluded.updated_hlc,
			deleted_at = excluded.deleted_at,
			deleted_hlc = excluded.deleted_hlc,
			server_seq = excluded.server_seq
	`), v.ID, v.DatabaseID, v.Name, v.ViewType, v.FilterJSON, v.SortJSON, v.VisiblePropsJSON, v.SortOrder, v.CreatedAt, v.UpdatedHLC, v.DeletedAt, v.DeletedHLC, v.ServerSeq)
	return err
}

func (t *sqlTxImpl) GetNote(ctx context.Context, id string) (*model.Note, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, folder_id, database_id, placement_hlc, title, plain_text, excerpt, cover_blob_hash, pinned,
		       created_at, updated_hlc, title_hlc, pinned_hlc, projection_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM notes WHERE id = ?
	`), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanNotes(rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}

func (t *sqlTxImpl) UpsertNote(ctx context.Context, n model.Note) error {
	pinnedInt := 0
	if n.Pinned {
		pinnedInt = 1
	}
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO notes (
			id, folder_id, database_id, placement_hlc, title, plain_text, excerpt, cover_blob_hash, pinned,
			created_at, updated_hlc, title_hlc, pinned_hlc, projection_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id = excluded.folder_id,
			database_id = excluded.database_id,
			placement_hlc = excluded.placement_hlc,
			title = excluded.title,
			plain_text = excluded.plain_text,
			excerpt = excluded.excerpt,
			cover_blob_hash = excluded.cover_blob_hash,
			pinned = excluded.pinned,
			updated_hlc = excluded.updated_hlc,
			title_hlc = excluded.title_hlc,
			pinned_hlc = excluded.pinned_hlc,
			projection_hlc = excluded.projection_hlc,
			deleted_at = excluded.deleted_at,
			deleted_hlc = excluded.deleted_hlc,
			revived_hlc = excluded.revived_hlc,
			server_seq = excluded.server_seq
	`), n.ID, n.FolderID, n.DatabaseID, n.PlacementHLC, n.Title, n.PlainText, n.Excerpt, n.CoverBlobHash, pinnedInt,
		n.CreatedAt, n.UpdatedHLC, n.TitleHLC, n.PinnedHLC, n.ProjectionHLC, n.DeletedAt, n.DeletedHLC, n.RevivedHLC, n.ServerSeq)
	return err
}

func (t *sqlTxImpl) ListActiveNotesByFolder(ctx context.Context, folderID string) ([]model.Note, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT id, folder_id, database_id, placement_hlc, title, plain_text, excerpt, cover_blob_hash, pinned,
		       created_at, updated_hlc, title_hlc, pinned_hlc, projection_hlc, deleted_at, deleted_hlc, revived_hlc, server_seq
		FROM notes
		WHERE folder_id = ? AND deleted_at IS NULL
		ORDER BY id ASC
	`), folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotes(rows)
}

func (t *sqlTxImpl) GetNotePropertyValue(ctx context.Context, noteID, propID string) (*model.NotePropertyValue, error) {
	var v model.NotePropertyValue
	var delAt sql.NullInt64
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT note_id, property_id, value_type, value_json, updated_hlc, deleted_at, server_seq
		FROM note_property_values
		WHERE note_id = ? AND property_id = ?
	`), noteID, propID).Scan(&v.NoteID, &v.PropertyID, &v.ValueType, &v.ValueJSON, &v.UpdatedHLC, &delAt, &v.ServerSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.DeletedAt = nullInt64Ptr(delAt)
	return &v, nil
}

func (t *sqlTxImpl) UpsertNotePropertyValue(ctx context.Context, v model.NotePropertyValue) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO note_property_values (note_id, property_id, value_type, value_json, updated_hlc, deleted_at, server_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (note_id, property_id) DO UPDATE SET
			value_type = excluded.value_type,
			value_json = excluded.value_json,
			updated_hlc = excluded.updated_hlc,
			deleted_at = excluded.deleted_at,
			server_seq = excluded.server_seq
	`), v.NoteID, v.PropertyID, v.ValueType, v.ValueJSON, v.UpdatedHLC, v.DeletedAt, v.ServerSeq)
	return err
}

// --- CRDT tx operations ---

func (t *sqlTxImpl) GetCRDTUpdateByOpID(ctx context.Context, opID string) (*model.NoteCRDTUpdate, error) {
	var u model.NoteCRDTUpdate
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT crdt_seq, note_id, op_id, device_id, update_bytes, created_at
		FROM note_crdt_updates WHERE op_id = ?
	`), opID).Scan(&u.CRDTSeq, &u.NoteID, &u.OpID, &u.DeviceID, &u.UpdateBytes, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (t *sqlTxImpl) InsertCRDTUpdate(ctx context.Context, u model.NoteCRDTUpdate) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO note_crdt_updates (crdt_seq, note_id, op_id, device_id, update_bytes, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`), u.CRDTSeq, u.NoteID, u.OpID, u.DeviceID, u.UpdateBytes, u.CreatedAt)
	return err
}

func (t *sqlTxImpl) GetLatestSnapshot(ctx context.Context, noteID string) (*model.NoteSnapshot, error) {
	return getLatestSnapshot(ctx, t.tx, t.dialect, noteID)
}

func (t *sqlTxImpl) GetMaxCRDTSeq(ctx context.Context, noteID string) (int64, error) {
	var maxUpdate sql.NullInt64
	if err := t.tx.QueryRowContext(ctx, t.rebind(`SELECT MAX(crdt_seq) FROM note_crdt_updates WHERE note_id = ?`), noteID).Scan(&maxUpdate); err != nil {
		return 0, err
	}
	var maxSnap sql.NullInt64
	if err := t.tx.QueryRowContext(ctx, t.rebind(`SELECT MAX(covers_seq) FROM note_snapshots WHERE note_id = ?`), noteID).Scan(&maxSnap); err != nil {
		return 0, err
	}
	res := int64(0)
	if maxUpdate.Valid && maxUpdate.Int64 > res {
		res = maxUpdate.Int64
	}
	if maxSnap.Valid && maxSnap.Int64 > res {
		res = maxSnap.Int64
	}
	return res, nil
}

func (t *sqlTxImpl) CountCRDTUpdatesSince(ctx context.Context, noteID string, afterSeq int64) (int64, int64, error) {
	var count int64
	var totalBytes sql.NullInt64
	err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT COUNT(*), COALESCE(SUM(LENGTH(update_bytes)), 0)
		FROM note_crdt_updates
		WHERE note_id = ? AND crdt_seq > ?
	`), noteID, afterSeq).Scan(&count, &totalBytes)
	if err != nil {
		return 0, 0, err
	}
	return count, totalBytes.Int64, nil
}

func (t *sqlTxImpl) InsertNoteSnapshot(ctx context.Context, snap model.NoteSnapshot) error {
	pruneInt := 0
	if snap.PruneEligible {
		pruneInt = 1
	}
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO note_snapshots (note_id, covers_seq, snapshot_bytes, state_vector, snapshot_sha256, size_bytes, prune_eligible, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (note_id, covers_seq) DO UPDATE SET
			snapshot_bytes = excluded.snapshot_bytes,
			state_vector = excluded.state_vector,
			snapshot_sha256 = excluded.snapshot_sha256,
			size_bytes = excluded.size_bytes,
			prune_eligible = excluded.prune_eligible,
			updated_at = excluded.updated_at,
			updated_by = excluded.updated_by
	`), snap.NoteID, snap.CoversSeq, snap.SnapshotBytes, snap.StateVector, snap.SnapshotSHA256, snap.SizeBytes, pruneInt, snap.UpdatedAt, snap.UpdatedBy)
	return err
}

func (t *sqlTxImpl) KeepRecentSnapshots(ctx context.Context, noteID string, keep int) error {
	if keep <= 0 {
		keep = 3
	}
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		DELETE FROM note_snapshots
		WHERE note_id = ?
		  AND covers_seq NOT IN (
			SELECT covers_seq FROM note_snapshots
			WHERE note_id = ?
			ORDER BY covers_seq DESC
			LIMIT ?
		  )
	`), noteID, noteID, keep)
	return err
}

func (t *sqlTxImpl) ListPrunableSnapshots(ctx context.Context, olderThanMs int64) ([]model.NoteSnapshot, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT note_id, MAX(covers_seq)
		FROM note_snapshots
		WHERE prune_eligible = 1 AND updated_at <= ?
		GROUP BY note_id
	`), olderThanMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.NoteSnapshot, 0)
	for rows.Next() {
		var s model.NoteSnapshot
		if err := rows.Scan(&s.NoteID, &s.CoversSeq); err != nil {
			return nil, err
		}
		s.PruneEligible = true
		out = append(out, s)
	}
	return out, rows.Err()
}

func (t *sqlTxImpl) DeleteCRDTUpdatesUpTo(ctx context.Context, noteID string, coversSeq int64) (int64, error) {
	res, err := t.tx.ExecContext(ctx, t.rebind(`
		DELETE FROM note_crdt_updates
		WHERE note_id = ? AND crdt_seq <= ?
	`), noteID, coversSeq)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// --- Blobs & BlobRefs tx operations ---

func (t *sqlTxImpl) GetBlob(ctx context.Context, sha256 string) (*model.Blob, error) {
	return getBlob(ctx, t.tx, t.dialect, sha256)
}

func (t *sqlTxImpl) UpsertBlob(ctx context.Context, b model.Blob) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`
		INSERT INTO blobs (sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sha256) DO UPDATE SET
			storage_id = excluded.storage_id,
			object_key = excluded.object_key,
			size_bytes = excluded.size_bytes,
			mime_type = excluded.mime_type,
			width = COALESCE(excluded.width, blobs.width),
			height = COALESCE(excluded.height, blobs.height),
			state = excluded.state,
			gc_eligible_at = excluded.gc_eligible_at
	`), b.SHA256, b.StorageID, b.ObjectKey, b.SizeBytes, b.MimeType, b.Width, b.Height, b.State, b.GCEligibleAt, b.CreatedAt)
	return err
}

func (t *sqlTxImpl) MarkBlobDeleting(ctx context.Context, sha256 string) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`UPDATE blobs SET state = 'deleting' WHERE sha256 = ?`), sha256)
	return err
}

func (t *sqlTxImpl) DeleteBlobRow(ctx context.Context, sha256 string) error {
	_, err := t.tx.ExecContext(ctx, t.rebind(`DELETE FROM blobs WHERE sha256 = ?`), sha256)
	return err
}

func (t *sqlTxImpl) SyncNoteBlobRefs(ctx context.Context, noteID string, activeHashes []string, nowMs, graceMs int64) error {
	activeSet := make(map[string]struct{}, len(activeHashes))
	for _, h := range activeHashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if len(h) == 64 {
			activeSet[h] = struct{}{}
		}
	}

	// Read currently active refs for this note.
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT blob_sha256 FROM blob_refs WHERE note_id = ? AND deleted_at IS NULL
	`), noteID)
	if err != nil {
		return err
	}
	var existingActive []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return err
		}
		existingActive = append(existingActive, sha)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// Upsert active refs and clear gc_eligible_at on referenced blobs.
	for sha := range activeSet {
		if _, err := t.tx.ExecContext(ctx, t.rebind(`
			INSERT INTO blob_refs (note_id, blob_sha256, updated_at, deleted_at)
			VALUES (?, ?, ?, NULL)
			ON CONFLICT (note_id, blob_sha256) DO UPDATE SET
				updated_at = excluded.updated_at,
				deleted_at = NULL
		`), noteID, sha, nowMs); err != nil {
			return err
		}
		if _, err := t.tx.ExecContext(ctx, t.rebind(`
			UPDATE blobs SET gc_eligible_at = NULL WHERE sha256 = ? AND state = 'ready'
		`), sha); err != nil {
			return err
		}
	}

	// Soft-delete refs that are no longer referenced by this note.
	for _, sha := range existingActive {
		if _, stillActive := activeSet[sha]; stillActive {
			continue
		}
		if _, err := t.tx.ExecContext(ctx, t.rebind(`
			UPDATE blob_refs SET deleted_at = ?, updated_at = ? WHERE note_id = ? AND blob_sha256 = ?
		`), nowMs, nowMs, noteID, sha); err != nil {
			return err
		}
		var remaining int64
		if err := t.tx.QueryRowContext(ctx, t.rebind(`
			SELECT COUNT(*) FROM blob_refs WHERE blob_sha256 = ? AND deleted_at IS NULL
		`), sha).Scan(&remaining); err != nil {
			return err
		}
		if remaining == 0 {
			eligibleAt := nowMs + graceMs
			if _, err := t.tx.ExecContext(ctx, t.rebind(`
				UPDATE blobs
				SET gc_eligible_at = ?
				WHERE sha256 = ? AND state = 'ready' AND gc_eligible_at IS NULL
			`), eligibleAt, sha); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *sqlTxImpl) RestoreNoteBlobRefs(ctx context.Context, noteID string, nowMs int64) error {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT blob_sha256 FROM blob_refs WHERE note_id = ? AND deleted_at IS NOT NULL
	`), noteID)
	if err != nil {
		return err
	}
	var hashes []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return err
		}
		hashes = append(hashes, sha)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(hashes) == 0 {
		return nil
	}
	if _, err := t.tx.ExecContext(ctx, t.rebind(`
		UPDATE blob_refs SET deleted_at = NULL, updated_at = ? WHERE note_id = ? AND deleted_at IS NOT NULL
	`), nowMs, noteID); err != nil {
		return err
	}
	for _, sha := range hashes {
		if _, err := t.tx.ExecContext(ctx, t.rebind(`
			UPDATE blobs SET gc_eligible_at = NULL WHERE sha256 = ? AND state = 'ready'
		`), sha); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTxImpl) ListExpiredPendingBlobs(ctx context.Context, cutoffMs int64) ([]model.Blob, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at
		FROM blobs
		WHERE state = 'pending' AND created_at < ?
	`), cutoffMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlobs(rows)
}

func (t *sqlTxImpl) ListGCEligibleReadyBlobs(ctx context.Context, nowMs, createdCutoffMs int64) ([]model.Blob, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT b.sha256, b.storage_id, b.object_key, b.size_bytes, b.mime_type, b.width, b.height, b.state, b.gc_eligible_at, b.created_at
		FROM blobs b
		WHERE b.state = 'ready'
		  AND b.created_at < ?
		  AND (b.gc_eligible_at IS NULL OR b.gc_eligible_at <= ?)
		  AND NOT EXISTS (
			SELECT 1 FROM blob_refs r
			WHERE r.blob_sha256 = b.sha256 AND r.deleted_at IS NULL
		  )
	`), createdCutoffMs, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlobs(rows)
}

func (t *sqlTxImpl) ListDeletingBlobs(ctx context.Context) ([]model.Blob, error) {
	rows, err := t.tx.QueryContext(ctx, t.rebind(`
		SELECT sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at
		FROM blobs
		WHERE state = 'deleting'
	`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlobs(rows)
}

// --- Log pruning ---

func (t *sqlTxImpl) PruneOldSyncEvents(ctx context.Context, cutoffMs int64) (int64, int64, error) {
	var maxSeq sql.NullInt64
	if err := t.tx.QueryRowContext(ctx, t.rebind(`
		SELECT MAX(server_seq) FROM sync_events WHERE created_at < ?
	`), cutoffMs).Scan(&maxSeq); err != nil {
		return 0, 0, err
	}
	if !maxSeq.Valid || maxSeq.Int64 <= 0 {
		var curMin int64
		_ = t.tx.QueryRowContext(ctx, t.rebind(`SELECT min_available_seq FROM instance_meta WHERE id = 1`)).Scan(&curMin)
		return curMin, 0, nil
	}

	res, err := t.tx.ExecContext(ctx, t.rebind(`
		DELETE FROM sync_events WHERE server_seq <= ?
	`), maxSeq.Int64)
	if err != nil {
		return 0, 0, err
	}
	deleted, _ := res.RowsAffected()

	_, err = t.tx.ExecContext(ctx, t.rebind(`
		UPDATE instance_meta
		SET min_available_seq = CASE WHEN ? > min_available_seq THEN ? ELSE min_available_seq END
		WHERE id = 1
	`), maxSeq.Int64, maxSeq.Int64)
	if err != nil {
		return 0, deleted, err
	}
	var newMin int64
	_ = t.tx.QueryRowContext(ctx, t.rebind(`SELECT min_available_seq FROM instance_meta WHERE id = 1`)).Scan(&newMin)
	return newMin, deleted, nil
}

func (t *sqlTxImpl) PruneOldAppliedOps(ctx context.Context, cutoffMs int64) (int64, error) {
	res, err := t.tx.ExecContext(ctx, t.rebind(`DELETE FROM applied_ops WHERE created_at < ?`), cutoffMs)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// --- Shared scan helpers ---

func getLatestSnapshot(ctx context.Context, q queryable, dialect Dialect, noteID string) (*model.NoteSnapshot, error) {
	var s model.NoteSnapshot
	var pruneInt int
	err := q.QueryRowContext(ctx, Rebind(dialect, `
		SELECT note_id, covers_seq, snapshot_bytes, state_vector, snapshot_sha256, size_bytes, prune_eligible, updated_at, updated_by
		FROM note_snapshots
		WHERE note_id = ?
		ORDER BY covers_seq DESC
		LIMIT 1
	`), noteID).Scan(&s.NoteID, &s.CoversSeq, &s.SnapshotBytes, &s.StateVector, &s.SnapshotSHA256, &s.SizeBytes, &pruneInt, &s.UpdatedAt, &s.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.PruneEligible = pruneInt != 0
	return &s, nil
}

func getBlob(ctx context.Context, q queryable, dialect Dialect, sha256 string) (*model.Blob, error) {
	rows, err := q.QueryContext(ctx, Rebind(dialect, `
		SELECT sha256, storage_id, object_key, size_bytes, mime_type, width, height, state, gc_eligible_at, created_at
		FROM blobs WHERE sha256 = ?
	`), sha256)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanBlobs(rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}

func scanFolders(rows *sql.Rows) ([]model.Folder, error) {
	out := make([]model.Folder, 0)
	for rows.Next() {
		var f model.Folder
		var parentID, delHLC, revHLC sql.NullString
		var delAt sql.NullInt64
		if err := rows.Scan(&f.ID, &parentID, &f.Name, &f.Icon, &f.SortOrder, &f.CreatedAt, &f.UpdatedHLC, &f.ParentHLC, &f.NameHLC, &f.SortHLC, &delAt, &delHLC, &revHLC, &f.ServerSeq); err != nil {
			return nil, err
		}
		f.ParentID = nullStringPtr(parentID)
		f.DeletedAt = nullInt64Ptr(delAt)
		f.DeletedHLC = nullStringPtr(delHLC)
		f.RevivedHLC = nullStringPtr(revHLC)
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanNotes(rows *sql.Rows) ([]model.Note, error) {
	out := make([]model.Note, 0)
	for rows.Next() {
		var n model.Note
		var folderID, dbID, delHLC, revHLC sql.NullString
		var delAt sql.NullInt64
		var pinnedInt int
		if err := rows.Scan(
			&n.ID, &folderID, &dbID, &n.PlacementHLC, &n.Title, &n.PlainText, &n.Excerpt, &n.CoverBlobHash, &pinnedInt,
			&n.CreatedAt, &n.UpdatedHLC, &n.TitleHLC, &n.PinnedHLC, &n.ProjectionHLC, &delAt, &delHLC, &revHLC, &n.ServerSeq,
		); err != nil {
			return nil, err
		}
		n.FolderID = nullStringPtr(folderID)
		n.DatabaseID = nullStringPtr(dbID)
		n.Pinned = model.FlexBool(pinnedInt != 0)
		n.DeletedAt = nullInt64Ptr(delAt)
		n.DeletedHLC = nullStringPtr(delHLC)
		n.RevivedHLC = nullStringPtr(revHLC)
		out = append(out, n)
	}
	return out, rows.Err()
}

func scanBlobs(rows *sql.Rows) ([]model.Blob, error) {
	out := make([]model.Blob, 0)
	for rows.Next() {
		var b model.Blob
		var width, height sql.NullInt64
		var gcAt sql.NullInt64
		if err := rows.Scan(&b.SHA256, &b.StorageID, &b.ObjectKey, &b.SizeBytes, &b.MimeType, &width, &height, &b.State, &gcAt, &b.CreatedAt); err != nil {
			return nil, err
		}
		if width.Valid {
			w := int(width.Int64)
			b.Width = &w
		}
		if height.Valid {
			h := int(height.Int64)
			b.Height = &h
		}
		b.GCEligibleAt = nullInt64Ptr(gcAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

func nullStringPtr(ns sql.NullString) *string {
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
