package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
)

// NoteSearchRow holds the minimal text columns returned by SearchNoteIDs without loading content_json.
type NoteSearchRow struct {
	ID        string
	Title     string
	PlainText string
}

// BacklinkSourceRow pairs an incoming note_links edge with its active source note's metadata columns
// (omitting content_json and plain_text).
type BacklinkSourceRow struct {
	Link   model.NoteLink
	Source model.Note
}

type readTxContextKey struct{}

type readTxEntry struct {
	store *SQLStore
	tx    *sql.Tx
}

type queryable interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SQLStore implements Store over dual-pool SQLite (1 writer connection + N read-only connections).
type SQLStore struct {
	writer *sql.DB
	reader *sql.DB

	syncMu               sync.RWMutex
	syncCapture          bool
	hlc                  *hlcClock
	onLocalSyncWrite     func()
	onLocalSyncListeners []func()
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
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = s.writer.ExecContext(ctx, "PRAGMA optimize")
		cancel()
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

func (s *SQLStore) readDB(ctx context.Context) queryable {
	if entry, ok := ctx.Value(readTxContextKey{}).(readTxEntry); ok && entry.store == s && entry.tx != nil {
		return entry.tx
	}
	return s.reader
}

// WithReadTx runs fn with all SQLStore reader queries bound to a single DEFERRED read-only
// snapshot transaction on the reader pool. Nested calls on the same store reuse the outer tx.
func (s *SQLStore) WithReadTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if entry, ok := ctx.Value(readTxContextKey{}).(readTxEntry); ok && entry.store == s && entry.tx != nil {
		return fn(ctx)
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rctx := context.WithValue(ctx, readTxContextKey{}, readTxEntry{store: s, tx: tx})
	return fn(rctx)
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
	return listFolders(ctx, s.readDB(ctx))
}

func (s *SQLStore) GetFolder(ctx context.Context, id string) (*model.Folder, error) {
	return getFolder(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListDatabases(ctx context.Context) ([]model.Database, error) {
	return listDatabases(ctx, s.readDB(ctx))
}

func (s *SQLStore) GetDatabase(ctx context.Context, id string) (*model.Database, error) {
	return getDatabase(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error) {
	return listPropertyDefs(ctx, s.readDB(ctx))
}

// ListPropertyDefsByDatabase returns property definitions belonging to the specified database.
func (s *SQLStore) ListPropertyDefsByDatabase(ctx context.Context, dbID string) ([]model.PropertyDefinition, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT id, database_id, name, type, config_json, sort_order, created_at, updated_at, deleted_at
		FROM property_definitions
		WHERE database_id = ?
		ORDER BY sort_order ASC, id ASC
	`, dbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPropertyDefs(rows)
}

func (s *SQLStore) GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error) {
	return getPropertyDef(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListViews(ctx context.Context) ([]model.View, error) {
	return listViews(ctx, s.readDB(ctx))
}

// ListViewsByDatabase returns views belonging to the specified database.
func (s *SQLStore) ListViewsByDatabase(ctx context.Context, dbID string) ([]model.View, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT id, database_id, name, view_type, filter_json, sort_json, visible_props_json, sort_order, created_at, updated_at, deleted_at
		FROM views
		WHERE database_id = ?
		ORDER BY sort_order ASC, id ASC
	`, dbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanViews(rows)
}

func (s *SQLStore) GetView(ctx context.Context, id string) (*model.View, error) {
	return getView(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListNotes(ctx context.Context) ([]model.Note, error) {
	return listNotes(ctx, s.readDB(ctx))
}

// ListNotesMetadata returns all notes omitting heavy content_json and plain_text columns
// for fast workspace snapshot loading and metadata lookups.
func (s *SQLStore) ListNotesMetadata(ctx context.Context) ([]model.Note, error) {
	return listNotesMetadata(ctx, s.readDB(ctx))
}

// ListActiveNotesMetadataByDatabase returns metadata columns (omitting content_json and plain_text)
// for all non-deleted notes in dbID ordered by updated_at DESC, id DESC.
func (s *SQLStore) ListActiveNotesMetadataByDatabase(ctx context.Context, dbID string) ([]model.Note, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT id, folder_id, database_id, title, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		WHERE database_id = ?
		  AND deleted_at IS NULL
		ORDER BY updated_at DESC, id DESC
	`, dbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNoteMetadataRows(rows)
}

// ListNotesMetadataByIDs returns note metadata rows (omitting content_json and plain_text) matching ids.
func (s *SQLStore) ListNotesMetadataByIDs(ctx context.Context, ids []string) ([]model.Note, error) {
	return listNotesMetadataByIDs(ctx, s.readDB(ctx), ids)
}

// ListNotesByIDs fetches full note rows for the given exact IDs in chunked IN queries (chunk size 200).
func (s *SQLStore) ListNotesByIDs(ctx context.Context, ids []string) ([]model.Note, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	q := s.readDB(ctx)
	out := make([]model.Note, 0, len(ids))
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		batch := ids[start:end]
		var sb strings.Builder
		sb.WriteString(`SELECT id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at FROM notes WHERE id IN (`)
		args := make([]any, len(batch))
		for i, id := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := q.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			n, scanErr := scanNoteRow(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			out = append(out, n)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// NoteExists reports whether a note row with the exact ID exists (active or soft-deleted)
// without reading content_json or plain_text.
func (s *SQLStore) NoteExists(ctx context.Context, id string) (bool, error) {
	var one int
	err := s.readDB(ctx).QueryRowContext(ctx, `SELECT 1 FROM notes WHERE id = ? LIMIT 1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// UniqueNoteShortID computes the shortest unique prefix among lengths 8, 12, and 16 via index probes.
func (s *SQLStore) UniqueNoteShortID(ctx context.Context, id string) (string, error) {
	return uniqueNoteShortIDInTx(ctx, s.readDB(ctx), id)
}

// UniqueNoteShortIDWithLengths returns the first prefix length in lengths that uniquely identifies id
// across all note rows via index range probes.
func (s *SQLStore) UniqueNoteShortIDWithLengths(ctx context.Context, id string, lengths []int) (string, error) {
	q := s.readDB(ctx)
	for _, l := range lengths {
		if l >= len(id) {
			return id, nil
		}
		cnt, err := countNotesWithIDPrefix(ctx, q, id[:l])
		if err != nil {
			return "", err
		}
		if cnt <= 1 {
			return id[:l], nil
		}
	}
	return id, nil
}

func (s *SQLStore) GetNote(ctx context.Context, id string) (*model.Note, error) {
	return getNote(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ListNotePreviewMeta(ctx context.Context, ids []string) (map[string]PreviewNoteMeta, error) {
	return listNotePreviewMeta(ctx, s.readDB(ctx), ids)
}

func (s *SQLStore) ListNotePreviewRows(ctx context.Context, ids []string) (map[string]PreviewNoteRow, error) {
	return listNotePreviewRows(ctx, s.readDB(ctx), ids)
}

func (s *SQLStore) ListNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error) {
	return listNotePropertyValues(ctx, s.readDB(ctx))
}

// ListActiveNotePropertyValues returns all non-deleted note property values, excluding tombstones.
func (s *SQLStore) ListActiveNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		WHERE deleted_at IS NULL
		ORDER BY note_id ASC, property_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotePropertyValues(rows)
}

func (s *SQLStore) ListNotePropertyValuesByNote(ctx context.Context, noteID string) ([]model.NotePropertyValue, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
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

// ListActiveNotePropertyValuesByNoteID returns non-deleted property values for a single note.
func (s *SQLStore) ListActiveNotePropertyValuesByNoteID(ctx context.Context, noteID string) ([]model.NotePropertyValue, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		WHERE note_id = ? AND deleted_at IS NULL
		ORDER BY property_id ASC
	`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotePropertyValues(rows)
}

// ListActiveNotePropertyValuesByDatabase returns non-deleted property values (including global tags)
// for all active notes belonging to dbID.
func (s *SQLStore) ListActiveNotePropertyValuesByDatabase(ctx context.Context, dbID string) ([]model.NotePropertyValue, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT pv.note_id, pv.property_id, pv.value_type, pv.value_json, pv.updated_at, pv.deleted_at
		FROM note_property_values pv
		INNER JOIN notes n ON n.id = pv.note_id
		WHERE n.database_id = ?
		  AND n.deleted_at IS NULL
		  AND pv.deleted_at IS NULL
		ORDER BY pv.note_id ASC, pv.property_id ASC
	`, dbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotePropertyValues(rows)
}

// LoadWorkspaceSchemaRaw loads only the tiny schema/hierarchy tables (databases, folders,
// property_definitions) without scanning notes, note_property_values, views, or templates.
func (s *SQLStore) LoadWorkspaceSchemaRaw(ctx context.Context) ([]model.Database, []model.Folder, []model.PropertyDefinition, error) {
	q := s.readDB(ctx)
	dbs, err := listDatabases(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	folders, err := listFolders(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	propDefs, err := listPropertyDefs(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	return dbs, folders, propDefs, nil
}

// LoadNotesMetadataAndTagValsByIDs fetches note metadata, tag property values, and exact unique
// short IDs strictly for the supplied candidate note IDs (used by selective FTS5 search to avoid
// scanning the entire workspace when FTS5 matches a small subset).
func (s *SQLStore) LoadNotesMetadataAndTagValsByIDs(ctx context.Context, ids []string) ([]model.Note, []model.NotePropertyValue, map[string]string, error) {
	if len(ids) == 0 {
		return nil, nil, nil, nil
	}
	q := s.readDB(ctx)
	notes, err := listNotesMetadataByIDs(ctx, q, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	var vals []model.NotePropertyValue
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		var sb strings.Builder
		sb.WriteString(`SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at FROM note_property_values WHERE property_id = ? AND note_id IN (`)
		args := make([]any, 0, len(batch)+1)
		args = append(args, model.SysPropTagsID)
		for i, id := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args = append(args, id)
		}
		sb.WriteByte(')')
		rows, qErr := q.QueryContext(ctx, sb.String(), args...)
		if qErr != nil {
			return nil, nil, nil, qErr
		}
		chunkVals, sErr := scanNotePropertyValues(rows)
		_ = rows.Close()
		if sErr != nil {
			return nil, nil, nil, sErr
		}
		vals = append(vals, chunkVals...)
	}
	shortIDs := make(map[string]string, len(notes))
	for _, n := range notes {
		sid, sErr := uniqueNoteShortIDInTx(ctx, q, n.ID)
		if sErr != nil {
			return nil, nil, nil, sErr
		}
		shortIDs[n.ID] = sid
	}
	return notes, vals, shortIDs, nil
}

// SingleNoteReadContext holds everything required to assemble NoteDetail for an exact note UUID
// inside a single read-only SQLite transaction without scanning notes or note_property_values.
type SingleNoteReadContext struct {
	Note         model.Note
	ShortID      string
	Databases    []model.Database
	Folders      []model.Folder
	PropertyDefs []model.PropertyDefinition
	PropVals     []model.NotePropertyValue
	Backlinks    []model.NoteLink
	Outlinks     []model.NoteLink
	LinkedNotes  []model.Note
}

func countNotesWithIDPrefix(ctx context.Context, q queryable, prefix string) (int, error) {
	b := []byte(prefix)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xff {
			b[i]++
			upper := string(b[:i+1])
			var cnt int
			err := q.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM (SELECT 1 FROM notes WHERE id >= ? AND id < ? LIMIT 2)`,
				prefix, upper,
			).Scan(&cnt)
			return cnt, err
		}
	}
	var cnt int
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (SELECT 1 FROM notes WHERE id >= ? LIMIT 2)`,
		prefix,
	).Scan(&cnt)
	return cnt, err
}

func uniqueNoteShortIDInTx(ctx context.Context, q queryable, id string) (string, error) {
	for _, l := range []int{8, 12, 16} {
		if len(id) <= l {
			return id, nil
		}
		cnt, err := countNotesWithIDPrefix(ctx, q, id[:l])
		if err != nil {
			return "", err
		}
		if cnt <= 1 {
			return id[:l], nil
		}
	}
	return id, nil
}

func listNotesMetadataByIDs(ctx context.Context, q queryable, ids []string) ([]model.Note, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]model.Note, 0, len(ids))
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		var sb strings.Builder
		sb.WriteString(`SELECT id, folder_id, database_id, title, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at FROM notes WHERE id IN (`)
		args := make([]any, len(batch))
		for i, id := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := q.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				n          model.Note
				folderID   sql.NullString
				databaseID sql.NullString
				pinnedInt  int
				inEnt      sql.NullInt64
				inStage    sql.NullInt64
				hidAt      sql.NullInt64
				delAt      sql.NullInt64
			)
			if err := rows.Scan(
				&n.ID, &folderID, &databaseID, &n.Title, &n.Excerpt,
				&n.CoverBlobHash, &pinnedInt, &n.InboxState, &inEnt, &inStage, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
			); err != nil {
				_ = rows.Close()
				return nil, err
			}
			n.FolderID = nullStrPtr(folderID)
			n.DatabaseID = nullStrPtr(databaseID)
			n.Pinned = pinnedInt != 0
			n.InboxEnteredAt = nullInt64Ptr(inEnt)
			n.InboxStageChangedAt = nullInt64Ptr(inStage)
			n.HiddenAt = nullInt64Ptr(hidAt)
			n.DeletedAt = nullInt64Ptr(delAt)
			out = append(out, n)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// LoadSingleNoteContext loads a single note plus its direct metadata/links in one read-only tx.
// Returns (nil, nil) if no note matches the exact ID.
func (s *SQLStore) LoadSingleNoteContext(ctx context.Context, noteID string) (*SingleNoteReadContext, error) {
	var tx queryable
	if entry, ok := ctx.Value(readTxContextKey{}).(readTxEntry); ok && entry.store == s && entry.tx != nil {
		tx = entry.tx
	} else {
		rtx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer func() { _ = rtx.Rollback() }()
		tx = rtx
	}

	note, err := getNote(ctx, tx, noteID)
	if err != nil || note == nil {
		return nil, err
	}
	shortID, err := uniqueNoteShortIDInTx(ctx, tx, note.ID)
	if err != nil {
		return nil, err
	}
	dbs, err := listDatabases(ctx, tx)
	if err != nil {
		return nil, err
	}
	folders, err := listFolders(ctx, tx)
	if err != nil {
		return nil, err
	}
	propDefs, err := listPropertyDefs(ctx, tx)
	if err != nil {
		return nil, err
	}
	pvRows, err := tx.QueryContext(ctx, `
		SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at
		FROM note_property_values
		WHERE note_id = ?
		ORDER BY property_id ASC
	`, note.ID)
	if err != nil {
		return nil, err
	}
	propVals, err := scanNotePropertyValues(pvRows)
	_ = pvRows.Close()
	if err != nil {
		return nil, err
	}
	blRows, err := tx.QueryContext(ctx, `
		SELECT l.source_note_id, l.target_note_id, l.heading, l.context, l.created_at
		FROM note_links l
		INNER JOIN notes src ON src.id = l.source_note_id
		WHERE l.target_note_id = ?
		  AND src.deleted_at IS NULL
		ORDER BY src.updated_at DESC, l.source_note_id DESC, l.heading ASC
	`, note.ID)
	if err != nil {
		return nil, err
	}
	backlinks, err := scanNoteLinks(blRows)
	_ = blRows.Close()
	if err != nil {
		return nil, err
	}
	olRows, err := tx.QueryContext(ctx, `
		SELECT source_note_id, target_note_id, heading, context, created_at
		FROM note_links
		WHERE source_note_id = ?
		ORDER BY created_at ASC, target_note_id ASC, heading ASC
	`, note.ID)
	if err != nil {
		return nil, err
	}
	outlinks, err := scanNoteLinks(olRows)
	_ = olRows.Close()
	if err != nil {
		return nil, err
	}
	var neighborIDs []string
	if len(backlinks) > 0 || len(outlinks) > 0 {
		seen := make(map[string]struct{}, len(backlinks)+len(outlinks)+1)
		seen[note.ID] = struct{}{}
		for _, l := range backlinks {
			if _, ok := seen[l.SourceNoteID]; !ok {
				seen[l.SourceNoteID] = struct{}{}
				neighborIDs = append(neighborIDs, l.SourceNoteID)
			}
		}
		for _, l := range outlinks {
			if _, ok := seen[l.TargetNoteID]; !ok {
				seen[l.TargetNoteID] = struct{}{}
				neighborIDs = append(neighborIDs, l.TargetNoteID)
			}
		}
	}
	linkedNotes, err := listNotesMetadataByIDs(ctx, tx, neighborIDs)
	if err != nil {
		return nil, err
	}
	return &SingleNoteReadContext{
		Note:         *note,
		ShortID:      shortID,
		Databases:    dbs,
		Folders:      folders,
		PropertyDefs: propDefs,
		PropVals:     propVals,
		Backlinks:    backlinks,
		Outlinks:     outlinks,
		LinkedNotes:  linkedNotes,
	}, nil
}

// GetNotePropertyValues returns all property values for a single note without scanning the entire table.
func (s *SQLStore) GetNotePropertyValues(ctx context.Context, noteID string) ([]model.NotePropertyValue, error) {
	return s.ListNotePropertyValuesByNote(ctx, noteID)
}

// SearchNoteIDs finds candidate notes matching all terms in title or plain_text without reading content_json.
// Terms with >= 3 UTF-8 runes use the FTS5 trigram index (notes_fts); 1-2 rune terms use SQL instr(lower(...)).
func (s *SQLStore) SearchNoteIDs(ctx context.Context, terms []string, includeDeleted bool, limit int) ([]NoteSearchRow, error) {
	var (
		ftsTerms      []string
		sqlShortTerms []string
		goTerms       []string
	)
	for _, raw := range terms {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" {
			continue
		}
		if strings.ContainsRune(t, 0) {
			goTerms = append(goTerms, t)
			continue
		}
		if utf8.RuneCountInString(t) >= 3 && !hasCasedNonASCII(t) {
			ftsTerms = append(ftsTerms, t)
		} else if !hasCasedNonASCII(t) {
			sqlShortTerms = append(sqlShortTerms, t)
		} else {
			goTerms = append(goTerms, t)
		}
	}
	if len(ftsTerms) == 0 && len(sqlShortTerms) == 0 && len(goTerms) == 0 {
		return nil, nil
	}

	var (
		sb   strings.Builder
		args []any
	)
	titleCol, bodyCol := "n.title", "n.plain_text"
	if len(ftsTerms) > 0 {
		phrases := make([]string, len(ftsTerms))
		for i, t := range ftsTerms {
			phrases[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		}
		sb.WriteString(`SELECT n.id, n.title, n.plain_text FROM notes_fts INNER JOIN notes n ON n.fts_rowid = notes_fts.rowid WHERE notes_fts MATCH ?`)
		if !includeDeleted {
			sb.WriteString(` AND n.deleted_at IS NULL`)
		}
		args = append(args, strings.Join(phrases, " AND "))
	} else {
		sb.WriteString(`SELECT n.id, n.title, n.plain_text FROM notes n WHERE 1=1`)
		if !includeDeleted {
			sb.WriteString(` AND n.deleted_at IS NULL`)
		}
	}
	for _, t := range sqlShortTerms {
		sb.WriteString(` AND (instr(lower(`)
		sb.WriteString(titleCol)
		sb.WriteString(`), ?) > 0 OR instr(lower(`)
		sb.WriteString(bodyCol)
		sb.WriteString(`), ?) > 0)`)
		args = append(args, t, t)
	}
	if limit > 0 && len(goTerms) == 0 {
		sb.WriteString(` LIMIT ?`)
		args = append(args, limit)
	}

	rows, err := s.readDB(ctx).QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []NoteSearchRow
	for rows.Next() {
		var r NoteSearchRow
		if err := rows.Scan(&r.ID, &r.Title, &r.PlainText); err != nil {
			return nil, err
		}
		if len(goTerms) > 0 {
			tl := strings.ToLower(r.Title)
			pl := strings.ToLower(r.PlainText)
			matched := true
			for _, gt := range goTerms {
				if !strings.Contains(tl, gt) && !strings.Contains(pl, gt) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// GetNotesPlainText fetches plain_text only for the requested note IDs (chunked for SQLite bind limits).
func (s *SQLStore) GetNotesPlainText(ctx context.Context, noteIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(noteIDs))
	if len(noteIDs) == 0 {
		return out, nil
	}
	const chunkSize = 500
	for start := 0; start < len(noteIDs); start += chunkSize {
		end := min(start+chunkSize, len(noteIDs))
		chunk := noteIDs[start:end]
		args := make([]any, len(chunk))
		var sb strings.Builder
		sb.WriteString(`SELECT id, plain_text FROM notes WHERE id IN (`)
		for i, id := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := s.readDB(ctx).QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, pt string
			if err := rows.Scan(&id, &pt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = pt
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// HasUnresolvedNoteLinks reports in O(1) via partial index whether any active note contains unresolved wikilinks.
func (s *SQLStore) HasUnresolvedNoteLinks(ctx context.Context) (bool, error) {
	var one int
	err := s.readDB(ctx).QueryRowContext(ctx, `SELECT 1 FROM notes WHERE has_unresolved_links = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ListNoteIDsWithUnresolvedLinks returns IDs of active notes flagged as having unresolved wikilinks.
func (s *SQLStore) ListNoteIDsWithUnresolvedLinks(ctx context.Context) ([]string, error) {
	return queryStringIDs(ctx, s.readDB(ctx), `SELECT id FROM notes WHERE has_unresolved_links = 1 AND deleted_at IS NULL`)
}

// HasTagPropertyValueSubstring reports whether any active sys_tags property value contains term
// (case-insensitive). Used by selective search to avoid treating uncatalogued raw tag IDs as
// mandatory text-only FTS terms.
func (s *SQLStore) HasTagPropertyValueSubstring(ctx context.Context, term string) (bool, error) {
	t := strings.ToLower(strings.TrimSpace(term))
	if t == "" {
		return false, nil
	}
	if !hasCasedNonASCII(t) && !strings.ContainsAny(t, "<>&\"\\") {
		var one int
		err := s.readDB(ctx).QueryRowContext(
			ctx,
			`SELECT 1 FROM note_property_values WHERE property_id = ? AND deleted_at IS NULL AND instr(lower(value_json), ?) > 0 LIMIT 1`,
			model.SysPropTagsID, t,
		).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	rows, err := s.readDB(ctx).QueryContext(
		ctx,
		`SELECT value_json FROM note_property_values WHERE property_id = ? AND deleted_at IS NULL`,
		model.SysPropTagsID,
	)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		if strings.Contains(strings.ToLower(raw), t) {
			return true, nil
		}
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil {
			for _, id := range arr {
				if strings.Contains(strings.ToLower(id), t) {
					return true, nil
				}
			}
		} else {
			var obj map[string]any
			if json.Unmarshal([]byte(raw), &obj) == nil {
				for id := range obj {
					if strings.Contains(strings.ToLower(id), t) {
						return true, nil
					}
				}
			}
		}
	}
	return false, rows.Err()
}

// ClearStaleUnresolvedLinksFlags clears has_unresolved_links on candidate notes
// (e.g., notes conservatively flagged during migration backfill that actually only contain resolved links).
// Each candidate's live content_json is re-read and verified inside the write transaction so a concurrent
// edit or sync replay occurring within the same millisecond cannot lose its unresolved-links flag.
func (s *SQLStore) ClearStaleUnresolvedLinksFlags(ctx context.Context, noteUpdatedAt map[string]int64) error {
	if len(noteUpdatedAt) == 0 {
		return nil
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	readStmt, err := tx.PrepareContext(ctx, `SELECT content_json FROM notes WHERE id = ? AND has_unresolved_links = 1`)
	if err != nil {
		return err
	}
	defer readStmt.Close()
	updateStmt, err := tx.PrepareContext(ctx, `UPDATE notes SET has_unresolved_links = 0 WHERE id = ? AND has_unresolved_links = 1`)
	if err != nil {
		return err
	}
	defer updateStmt.Close()
	for id := range noteUpdatedAt {
		var contentJSON string
		err := readStmt.QueryRowContext(ctx, id).Scan(&contentJSON)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if contentHasUnresolvedNoteLinks(contentJSON) {
			continue
		}
		if _, err := updateStmt.ExecContext(ctx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) GetBlob(ctx context.Context, sha256 string) (*model.Blob, error) {
	return getBlob(ctx, s.readDB(ctx), sha256)
}

func (s *SQLStore) ListBlobs(ctx context.Context) ([]model.Blob, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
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
	return listTemplates(ctx, s.readDB(ctx))
}

func (s *SQLStore) GetTemplate(ctx context.Context, id string) (*model.Template, error) {
	return getTemplate(ctx, s.readDB(ctx), id)
}

func (s *SQLStore) ReplaceNoteLinks(ctx context.Context, sourceNoteID string, links []model.NoteLink) error {
	return s.WithTx(ctx, func(tx Tx) error {
		return tx.ReplaceNoteLinks(ctx, sourceNoteID, links)
	})
}

func (s *SQLStore) ListBacklinks(ctx context.Context, targetNoteID string) ([]model.NoteLink, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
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

// ListBacklinkSources returns incoming note_links from active source notes joined with each source
// note's metadata columns (omitting content_json and plain_text) via idx_note_links_target.
func (s *SQLStore) ListBacklinkSources(ctx context.Context, targetNoteID string) ([]BacklinkSourceRow, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT
			l.source_note_id, l.target_note_id, l.heading, l.context, l.created_at,
			src.id, src.folder_id, src.database_id, src.title, src.excerpt,
			src.cover_blob_hash, src.pinned, src.created_at, src.updated_at, src.hidden_at, src.deleted_at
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
	var out []BacklinkSourceRow
	for rows.Next() {
		var (
			row        BacklinkSourceRow
			folderID   sql.NullString
			databaseID sql.NullString
			pinnedInt  int
			hidAt      sql.NullInt64
			delAt      sql.NullInt64
		)
		if err := rows.Scan(
			&row.Link.SourceNoteID, &row.Link.TargetNoteID, &row.Link.Heading, &row.Link.Context, &row.Link.CreatedAt,
			&row.Source.ID, &folderID, &databaseID, &row.Source.Title, &row.Source.Excerpt,
			&row.Source.CoverBlobHash, &pinnedInt, &row.Source.CreatedAt, &row.Source.UpdatedAt, &hidAt, &delAt,
		); err != nil {
			return nil, err
		}
		row.Source.FolderID = nullStrPtr(folderID)
		row.Source.DatabaseID = nullStrPtr(databaseID)
		row.Source.Pinned = model.FlexBool(pinnedInt != 0)
		row.Source.HiddenAt = nullInt64Ptr(hidAt)
		row.Source.DeletedAt = nullInt64Ptr(delAt)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *SQLStore) ListOutlinks(ctx context.Context, sourceNoteID string) ([]model.NoteLink, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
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

// ListOutlinksForNotes fetches all outgoing note_links for the specified source note IDs in batched IN queries.
func (s *SQLStore) ListOutlinksForNotes(ctx context.Context, noteIDs []string) ([]model.NoteLink, error) {
	if len(noteIDs) == 0 {
		return nil, nil
	}
	var out []model.NoteLink
	const chunkSize = 500
	for start := 0; start < len(noteIDs); start += chunkSize {
		end := min(start+chunkSize, len(noteIDs))
		chunk := noteIDs[start:end]
		args := make([]any, len(chunk))
		var sb strings.Builder
		sb.WriteString(`SELECT source_note_id, target_note_id, heading, context, created_at FROM note_links WHERE source_note_id IN (`)
		for i, id := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := s.readDB(ctx).QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		batch, scanErr := scanNoteLinks(rows)
		_ = rows.Close()
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, batch...)
	}
	return out, nil
}

func (s *SQLStore) GetBacklinkCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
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
	return listNoteRevisions(ctx, s.readDB(ctx), noteID, limit)
}

// ListNoteRevisionsMetadata returns revision list headers and plain_text while omitting heavy content_json.
func (s *SQLStore) ListNoteRevisionsMetadata(ctx context.Context, noteID string, limit int) ([]model.NoteRevision, error) {
	return listNoteRevisionsMetadata(ctx, s.readDB(ctx), noteID, limit)
}

func (s *SQLStore) GetNoteRevision(ctx context.Context, noteID, revID string) (*model.NoteRevision, error) {
	return getNoteRevision(ctx, s.readDB(ctx), noteID, revID)
}

func (s *SQLStore) GetLatestNoteRevision(ctx context.Context, noteID string) (*model.NoteRevision, error) {
	return getLatestNoteRevision(ctx, s.readDB(ctx), noteID)
}

// GetLatestNoteRevisionCreatedAt fetches only the created_at timestamp of the newest revision for noteID.
func (s *SQLStore) GetLatestNoteRevisionCreatedAt(ctx context.Context, noteID string) (int64, bool, error) {
	return getLatestNoteRevisionCreatedAt(ctx, s.readDB(ctx), noteID)
}

// ListAllNoteRevisions returns every persisted note revision across all notes in deterministic order.
func (s *SQLStore) ListAllNoteRevisions(ctx context.Context) ([]model.NoteRevision, error) {
	rows, err := s.readDB(ctx).QueryContext(ctx, `
		SELECT id, note_id, title, content_json, plain_text, reason, created_at
		FROM note_revisions
		ORDER BY note_id ASC, created_at ASC, id ASC
	`)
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

func (s *SQLStore) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error) {
	return listWhiteboards(ctx, s.readDB(ctx), includeDeleted, includeEmbedded)
}

func (s *SQLStore) ListWhiteboardSummaries(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error) {
	return listWhiteboardSummaries(ctx, s.readDB(ctx), includeDeleted, includeEmbedded)
}

func (s *SQLStore) GetWhiteboard(ctx context.Context, id string) (*model.Whiteboard, error) {
	return getWhiteboard(ctx, s.readDB(ctx), id)
}

// ListWorkspacePrefs returns all rows from workspace_prefs ordered by key ascending.
func (s *SQLStore) ListWorkspacePrefs(ctx context.Context) ([]model.WorkspacePref, error) {
	return listWorkspacePrefs(ctx, s.readDB(ctx))
}

// GetWorkspacePref returns a single workspace_prefs row by key, or (nil, nil) when absent.
func (s *SQLStore) GetWorkspacePref(ctx context.Context, key string) (*model.WorkspacePref, error) {
	return getWorkspacePref(ctx, s.readDB(ctx), strings.TrimSpace(key))
}

// UpsertWorkspacePref writes a single workspace_prefs row and records a sync outbox upsert when capturing.
func (s *SQLStore) UpsertWorkspacePref(ctx context.Context, pref model.WorkspacePref) error {
	return s.WithTx(ctx, func(tx Tx) error {
		return tx.(*sqlTx).UpsertWorkspacePref(ctx, pref)
	})
}

// DeleteWorkspacePrefRow deletes a single workspace_prefs row and records a sync outbox tombstone when capturing.
func (s *SQLStore) DeleteWorkspacePrefRow(ctx context.Context, key string) error {
	return s.WithTx(ctx, func(tx Tx) error {
		return tx.(*sqlTx).DeleteWorkspacePrefRow(ctx, key)
	})
}

// UpsertWorkspacePrefsBatch atomically applies upserts and deletes inside a single write transaction,
// only writing and emitting sync outbox entries for keys whose ValueJSON actually changed or existed when deleting.
func (s *SQLStore) UpsertWorkspacePrefsBatch(ctx context.Context, upserts []model.WorkspacePref, deletes []string) error {
	_, err := s.UpsertWorkspacePrefsBatchChanged(ctx, upserts, deletes)
	return err
}

// UpsertWorkspacePrefsBatchChanged behaves identically to UpsertWorkspacePrefsBatch and reports
// whether at least one workspace_prefs row was actually inserted, modified, or deleted.
func (s *SQLStore) UpsertWorkspacePrefsBatchChanged(ctx context.Context, upserts []model.WorkspacePref, deletes []string) (bool, error) {
	if len(upserts) == 0 && len(deletes) == 0 {
		return false, nil
	}
	changed := false
	err := s.WithTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		for _, pref := range upserts {
			key := strings.TrimSpace(pref.Key)
			if key == "" {
				continue
			}
			pref.Key = key
			existing, err := getWorkspacePref(ctx, stx.tx, key)
			if err != nil {
				return err
			}
			if existing != nil && existing.ValueJSON == pref.ValueJSON {
				continue
			}
			if err := stx.UpsertWorkspacePref(ctx, pref); err != nil {
				return err
			}
			changed = true
		}
		for _, rawKey := range deletes {
			key := strings.TrimSpace(rawKey)
			if key == "" {
				continue
			}
			existing, err := getWorkspacePref(ctx, stx.tx, key)
			if err != nil {
				return err
			}
			if existing == nil {
				continue
			}
			if err := stx.DeleteWorkspacePrefRow(ctx, key); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// --- Transaction implementation ---

type sqlTx struct {
	tx                   *sql.Tx
	store                *SQLStore
	captureOutbox        bool
	suppressOutbox       bool
	enqueuedCount        int
	forcedOutboxEnqueued bool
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

func (t *sqlTx) ListNotePreviewMeta(ctx context.Context, ids []string) (map[string]PreviewNoteMeta, error) {
	return listNotePreviewMeta(ctx, t.tx, ids)
}

func (t *sqlTx) ListNotePreviewRows(ctx context.Context, ids []string) (map[string]PreviewNoteRow, error) {
	return listNotePreviewRows(ctx, t.tx, ids)
}

func (t *sqlTx) UpsertNote(ctx context.Context, n model.Note) error {
	contentStr := string(n.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	return t.upsertNoteWithFlag(ctx, n, contentStr, contentHasUnresolvedNoteLinks(contentStr))
}

// UpsertNoteWithLinkFlag inserts or updates a note using a caller-computed hasUnresolvedLinks flag
// instead of re-unmarshaling content_json to scan for unresolved noteLink nodes.
func (t *sqlTx) UpsertNoteWithLinkFlag(ctx context.Context, n model.Note, hasUnresolvedLinks bool) error {
	contentStr := string(n.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
		hasUnresolvedLinks = false
	}
	return t.upsertNoteWithFlag(ctx, n, contentStr, hasUnresolvedLinks)
}

func (t *sqlTx) upsertNoteWithFlag(ctx context.Context, n model.Note, contentStr string, hasUnresolvedLinks bool) error {
	n.ContentJSON = json.RawMessage(contentStr)
	pinnedInt := 0
	if n.Pinned {
		pinnedInt = 1
	}
	unresolvedInt := 0
	if hasUnresolvedLinks {
		unresolvedInt = 1
	}
	hasHTMLInt := 0
	if contentHasHTMLBlock(contentStr) {
		hasHTMLInt = 1
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO notes (id, folder_id, database_id, title, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, has_unresolved_links, has_html_block, created_at, updated_at, hidden_at, deleted_at, plain_text, content_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id              = excluded.folder_id,
			database_id            = excluded.database_id,
			title                  = excluded.title,
			excerpt                = excluded.excerpt,
			cover_blob_hash        = excluded.cover_blob_hash,
			pinned                 = excluded.pinned,
			inbox_state            = excluded.inbox_state,
			inbox_entered_at       = excluded.inbox_entered_at,
			inbox_stage_changed_at = excluded.inbox_stage_changed_at,
			has_unresolved_links   = excluded.has_unresolved_links,
			has_html_block         = excluded.has_html_block,
			updated_at             = excluded.updated_at,
			hidden_at              = excluded.hidden_at,
			deleted_at             = excluded.deleted_at,
			plain_text             = excluded.plain_text,
			content_json           = excluded.content_json
	`, n.ID, strPtrArg(n.FolderID), strPtrArg(n.DatabaseID), n.Title, n.Excerpt, n.CoverBlobHash, pinnedInt, n.InboxState, int64PtrArg(n.InboxEnteredAt), int64PtrArg(n.InboxStageChangedAt), unresolvedInt, hasHTMLInt, n.CreatedAt, n.UpdatedAt, int64PtrArg(n.HiddenAt), int64PtrArg(n.DeletedAt), n.PlainText, contentStr)
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNote, n.ID, SyncOpUpsert, n)
}

// ListNoteDatabaseIDs returns a map of existing note ID -> database_id for the supplied IDs in chunked queries.
func (t *sqlTx) ListNoteDatabaseIDs(ctx context.Context, ids []string) (map[string]*string, error) {
	out := make(map[string]*string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		batch := ids[start:end]
		var sb strings.Builder
		sb.WriteString(`SELECT id, database_id FROM notes WHERE id IN (`)
		args := make([]any, len(batch))
		for i, id := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := t.tx.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id   string
				dbID sql.NullString
			)
			if err := rows.Scan(&id, &dbID); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = nullStrPtr(dbID)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// ListActiveNotePropertyValuesByNotesAndProp returns non-deleted property values for propID
// across the specified note IDs using chunked IN queries.
func (t *sqlTx) ListActiveNotePropertyValuesByNotesAndProp(ctx context.Context, noteIDs []string, propID string) ([]model.NotePropertyValue, error) {
	if len(noteIDs) == 0 {
		return nil, nil
	}
	var out []model.NotePropertyValue
	const chunkSize = 200
	for start := 0; start < len(noteIDs); start += chunkSize {
		end := min(start+chunkSize, len(noteIDs))
		batch := noteIDs[start:end]
		var sb strings.Builder
		sb.WriteString(`SELECT note_id, property_id, value_type, value_json, updated_at, deleted_at FROM note_property_values WHERE property_id = ? AND deleted_at IS NULL AND note_id IN (`)
		args := make([]any, 0, len(batch)+1)
		args = append(args, propID)
		for i, id := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args = append(args, id)
		}
		sb.WriteByte(')')
		rows, err := t.tx.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		chunkVals, scanErr := scanNotePropertyValues(rows)
		_ = rows.Close()
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, chunkVals...)
	}
	return out, nil
}

func (t *sqlTx) DeleteNoteRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ? OR target_note_id = ?`, id, id); err != nil {
		return err
	}
	if err := t.DeleteNoteRevisionsByNote(ctx, id); err != nil {
		return err
	}
	if err := t.DeleteNotePropertyValuesByNote(ctx, id); err != nil {
		return err
	}
	if err := t.DeleteCommentThreadsByNote(ctx, id); err != nil {
		return err
	}
	widthKey := model.PrefKeyNotePageWidthPrefix + id
	res, err := t.tx.ExecContext(ctx, `DELETE FROM workspace_prefs WHERE key = ?`, widthKey)
	if err != nil {
		return err
	}
	if t.capturing() {
		if affected, aErr := res.RowsAffected(); aErr == nil && affected > 0 {
			if err := t.recordOutbox(ctx, SyncEntityWorkspacePref, widthKey, SyncOpTombstone, nil); err != nil {
				return err
			}
		}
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

func (t *sqlTx) DeleteBlobRow(ctx context.Context, sha256 string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM blobs WHERE sha256 = ?`, sha256); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityBlob, sha256, SyncOpTombstone, nil)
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
	type linkKey struct {
		targetID string
		heading  string
	}
	var deduped []model.NoteLink
	var seen map[linkKey]string
	if len(links) > 0 {
		seen = make(map[linkKey]string, len(links))
		deduped = make([]model.NoteLink, 0, len(links))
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
			seen[key] = l.Context
			l.TargetNoteID = targetID
			l.Heading = heading
			deduped = append(deduped, l)
		}
	}

	if len(deduped) == 0 {
		var exists int
		err := t.tx.QueryRowContext(ctx, `SELECT 1 FROM note_links WHERE source_note_id = ? LIMIT 1`, sourceNoteID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ?`, sourceNoteID)
		return err
	}

	// Skip DELETE + INSERT when stored outgoing links are already identical.
	rows, err := t.tx.QueryContext(ctx, `SELECT target_note_id, heading, context FROM note_links WHERE source_note_id = ?`, sourceNoteID)
	if err != nil {
		return err
	}
	existingCount := 0
	unchanged := true
	for rows.Next() {
		var tid, heading, ctxText string
		if err := rows.Scan(&tid, &heading, &ctxText); err != nil {
			_ = rows.Close()
			return err
		}
		existingCount++
		if wantCtx, ok := seen[linkKey{targetID: tid, heading: heading}]; !ok || wantCtx != ctxText {
			unchanged = false
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if unchanged && existingCount == len(deduped) {
		return nil
	}

	if existingCount > 0 {
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_links WHERE source_note_id = ?`, sourceNoteID); err != nil {
			return err
		}
	}
	for _, l := range deduped {
		if _, err := t.tx.ExecContext(ctx, `
			INSERT INTO note_links (source_note_id, target_note_id, heading, context, created_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (source_note_id, target_note_id, heading) DO UPDATE SET
				context    = excluded.context,
				created_at = excluded.created_at
		`, sourceNoteID, l.TargetNoteID, l.Heading, l.Context, l.CreatedAt); err != nil {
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

// GetLatestNoteRevisionCreatedAt fetches only created_at of the newest revision inside a write transaction.
func (t *sqlTx) GetLatestNoteRevisionCreatedAt(ctx context.Context, noteID string) (int64, bool, error) {
	return getLatestNoteRevisionCreatedAt(ctx, t.tx, noteID)
}

func (t *sqlTx) InsertNoteRevision(ctx context.Context, rev model.NoteRevision) error {
	contentStr := string(rev.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	rev.ContentJSON = json.RawMessage(contentStr)
	reason := strings.TrimSpace(rev.Reason)
	if reason == "" {
		reason = "auto"
	}
	rev.Reason = reason
	if _, err := t.tx.ExecContext(ctx, `
		INSERT INTO note_revisions (id, note_id, title, content_json, plain_text, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, rev.ID, rev.NoteID, rev.Title, contentStr, rev.PlainText, reason, rev.CreatedAt); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNoteRevision, rev.ID, SyncOpUpsert, rev)
}

func (t *sqlTx) UpsertNoteRevision(ctx context.Context, rev model.NoteRevision) error {
	contentStr := string(rev.ContentJSON)
	if contentStr == "" {
		contentStr = `{"type":"doc","content":[{"type":"paragraph"}]}`
	}
	rev.ContentJSON = json.RawMessage(contentStr)
	reason := strings.TrimSpace(rev.Reason)
	if reason == "" {
		reason = "auto"
	}
	rev.Reason = reason
	if _, err := t.tx.ExecContext(ctx, `
		INSERT INTO note_revisions (id, note_id, title, content_json, plain_text, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			note_id      = excluded.note_id,
			title        = excluded.title,
			content_json = excluded.content_json,
			plain_text   = excluded.plain_text,
			reason       = excluded.reason,
			created_at   = excluded.created_at
	`, rev.ID, rev.NoteID, rev.Title, contentStr, rev.PlainText, reason, rev.CreatedAt); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNoteRevision, rev.ID, SyncOpUpsert, rev)
}

func (t *sqlTx) PruneNoteRevisions(ctx context.Context, noteID string, keep int) error {
	if keep <= 0 {
		return nil
	}
	var prunedIDs []string
	if t.capturing() {
		var err error
		prunedIDs, err = queryStringIDs(ctx, t.tx, `
			SELECT id FROM note_revisions
			WHERE note_id = ?
			  AND id NOT IN (
			      SELECT id FROM note_revisions
			      WHERE note_id = ?
			      ORDER BY created_at DESC, id DESC
			      LIMIT ?
			  )
			ORDER BY created_at ASC, id ASC
		`, noteID, noteID, keep)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `
		DELETE FROM note_revisions
		WHERE note_id = ?
		  AND id NOT IN (
		      SELECT id FROM note_revisions
		      WHERE note_id = ?
		      ORDER BY created_at DESC, id DESC
		      LIMIT ?
		  )
	`, noteID, noteID, keep); err != nil {
		return err
	}
	for _, id := range prunedIDs {
		if err := t.recordOutbox(ctx, SyncEntityNoteRevision, id, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) DeleteNoteRevisionsByNote(ctx context.Context, noteID string) error {
	var revIDs []string
	if t.capturing() {
		var err error
		revIDs, err = queryStringIDs(ctx, t.tx, `SELECT id FROM note_revisions WHERE note_id = ? ORDER BY created_at ASC, id ASC`, noteID)
		if err != nil {
			return err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_revisions WHERE note_id = ?`, noteID); err != nil {
		return err
	}
	for _, id := range revIDs {
		if err := t.recordOutbox(ctx, SyncEntityNoteRevision, id, SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *sqlTx) DeleteNoteRevisionRow(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM note_revisions WHERE id = ?`, id); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityNoteRevision, id, SyncOpTombstone, nil)
}

func (t *sqlTx) ListWorkspacePrefs(ctx context.Context) ([]model.WorkspacePref, error) {
	return listWorkspacePrefs(ctx, t.tx)
}

func (t *sqlTx) GetWorkspacePref(ctx context.Context, key string) (*model.WorkspacePref, error) {
	return getWorkspacePref(ctx, t.tx, strings.TrimSpace(key))
}

func (t *sqlTx) UpsertWorkspacePref(ctx context.Context, pref model.WorkspacePref) error {
	pref.Key = strings.TrimSpace(pref.Key)
	if _, err := t.tx.ExecContext(ctx, `
		INSERT INTO workspace_prefs (key, value_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET
			value_json = excluded.value_json,
			updated_at = excluded.updated_at
	`, pref.Key, pref.ValueJSON, pref.UpdatedAt); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityWorkspacePref, pref.Key, SyncOpUpsert, pref)
}

func (t *sqlTx) DeleteWorkspacePrefRow(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM workspace_prefs WHERE key = ?`, key); err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityWorkspacePref, key, SyncOpTombstone, nil)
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
	elemCount, attachedIDs, attachedJSON := summarizeWhiteboardScene(wb.SceneJSON)
	wb.ElementCount = elemCount
	wb.AttachedNoteIDs = attachedIDs
	pinnedInt := 0
	if wb.Pinned {
		pinnedInt = 1
	}
	embeddedInt := 0
	if wb.IsEmbedded {
		embeddedInt = 1
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO whiteboards (id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, element_count, attached_note_ids_json, created_at, updated_at, hidden_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			folder_id              = excluded.folder_id,
			title                  = excluded.title,
			scene_json             = excluded.scene_json,
			thumbnail_svg          = excluded.thumbnail_svg,
			pinned                 = excluded.pinned,
			is_embedded            = excluded.is_embedded,
			element_count          = excluded.element_count,
			attached_note_ids_json = excluded.attached_note_ids_json,
			updated_at             = excluded.updated_at,
			hidden_at              = excluded.hidden_at,
			deleted_at             = excluded.deleted_at
	`, wb.ID, strPtrArg(wb.FolderID), wb.Title, sceneStr, wb.ThumbnailSVG, pinnedInt, embeddedInt, elemCount, attachedJSON, wb.CreatedAt, wb.UpdatedAt, int64PtrArg(wb.HiddenAt), int64PtrArg(wb.DeletedAt))
	if err != nil {
		return err
	}
	return t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, stripWhiteboardForOutbox(wb))
}

func stripWhiteboardForOutbox(wb model.Whiteboard) model.Whiteboard {
	wb.ElementCount = 0
	wb.AttachedNoteIDs = nil
	wb.Hidden = false
	wb.EffectiveHidden = false
	return wb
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
			if err := t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, stripWhiteboardForOutbox(*wb)); err != nil {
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
			if err := t.recordOutbox(ctx, SyncEntityWhiteboard, wb.ID, SyncOpUpsert, stripWhiteboardForOutbox(*wb)); err != nil {
				return err
			}
		}
	}
	return nil
}

func listWorkspacePrefs(ctx context.Context, q queryable) ([]model.WorkspacePref, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT key, value_json, updated_at
		FROM workspace_prefs
		ORDER BY key ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.WorkspacePref
	for rows.Next() {
		var p model.WorkspacePref
		if err := rows.Scan(&p.Key, &p.ValueJSON, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func getWorkspacePref(ctx context.Context, q queryable, key string) (*model.WorkspacePref, error) {
	var p model.WorkspacePref
	err := q.QueryRowContext(ctx, `
		SELECT key, value_json, updated_at
		FROM workspace_prefs
		WHERE key = ?
	`, key).Scan(&p.Key, &p.ValueJSON, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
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

func listNoteRevisionsMetadata(ctx context.Context, q queryable, noteID string, limit int) ([]model.NoteRevision, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := q.QueryContext(ctx, `
		SELECT id, note_id, title, plain_text, reason, created_at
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
		var r model.NoteRevision
		if err := rows.Scan(&r.ID, &r.NoteID, &r.Title, &r.PlainText, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func getLatestNoteRevisionCreatedAt(ctx context.Context, q queryable, noteID string) (int64, bool, error) {
	var createdAt int64
	err := q.QueryRowContext(ctx, `
		SELECT created_at
		FROM note_revisions
		WHERE note_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, noteID).Scan(&createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return createdAt, true, nil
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
	return scanPropertyDefs(rows)
}

func scanPropertyDefs(rows *sql.Rows) ([]model.PropertyDefinition, error) {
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
	return scanViews(rows)
}

func scanViews(rows *sql.Rows) ([]model.View, error) {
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
		SELECT id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at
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
		SELECT id, folder_id, database_id, title, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		ORDER BY updated_at DESC, id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNoteMetadataRows(rows)
}

func scanNoteMetadataRows(rows *sql.Rows) ([]model.Note, error) {
	var out []model.Note
	for rows.Next() {
		var (
			n          model.Note
			folderID   sql.NullString
			databaseID sql.NullString
			pinnedInt  int
			inEnt      sql.NullInt64
			inStage    sql.NullInt64
			hidAt      sql.NullInt64
			delAt      sql.NullInt64
		)
		if err := rows.Scan(
			&n.ID, &folderID, &databaseID, &n.Title, &n.Excerpt,
			&n.CoverBlobHash, &pinnedInt, &n.InboxState, &inEnt, &inStage, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
		); err != nil {
			return nil, err
		}
		n.FolderID = nullStrPtr(folderID)
		n.DatabaseID = nullStrPtr(databaseID)
		n.Pinned = pinnedInt != 0
		n.InboxEnteredAt = nullInt64Ptr(inEnt)
		n.InboxStageChangedAt = nullInt64Ptr(inStage)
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
		inEnt      sql.NullInt64
		inStage    sql.NullInt64
		hidAt      sql.NullInt64
		delAt      sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, folder_id, database_id, title, content_json, plain_text, excerpt, cover_blob_hash, pinned, inbox_state, inbox_entered_at, inbox_stage_changed_at, created_at, updated_at, hidden_at, deleted_at
		FROM notes
		WHERE id = ?
	`, id).Scan(
		&n.ID, &folderID, &databaseID, &n.Title, &contentStr, &n.PlainText, &n.Excerpt,
		&n.CoverBlobHash, &pinnedInt, &n.InboxState, &inEnt, &inStage, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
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
	n.InboxEnteredAt = nullInt64Ptr(inEnt)
	n.InboxStageChangedAt = nullInt64Ptr(inStage)
	n.HiddenAt = nullInt64Ptr(hidAt)
	n.DeletedAt = nullInt64Ptr(delAt)
	return &n, nil
}

func listNotePreviewMeta(ctx context.Context, q queryable, ids []string) (map[string]PreviewNoteMeta, error) {
	out := make(map[string]PreviewNoteMeta, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]
		args := make([]any, len(chunk))
		var sb strings.Builder
		sb.WriteString(`SELECT id, updated_at, COALESCE(cover_blob_hash, '') FROM notes WHERE deleted_at IS NULL AND id IN (`)
		for i, id := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := q.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var meta PreviewNoteMeta
			if err := rows.Scan(&meta.ID, &meta.UpdatedAt, &meta.CoverBlobHash); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[meta.ID] = meta
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func listNotePreviewRows(ctx context.Context, q queryable, ids []string) (map[string]PreviewNoteRow, error) {
	out := make(map[string]PreviewNoteRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]
		args := make([]any, len(chunk))
		var sb strings.Builder
		sb.WriteString(`SELECT id, updated_at, COALESCE(cover_blob_hash, ''), content_json FROM notes WHERE deleted_at IS NULL AND id IN (`)
		for i, id := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args[i] = id
		}
		sb.WriteByte(')')
		rows, err := q.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				row        PreviewNoteRow
				contentStr string
			)
			if err := rows.Scan(&row.ID, &row.UpdatedAt, &row.CoverBlobHash, &contentStr); err != nil {
				_ = rows.Close()
				return nil, err
			}
			row.ContentJSON = json.RawMessage(contentStr)
			out[row.ID] = row
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func scanNoteRow(rows *sql.Rows) (model.Note, error) {
	var (
		n          model.Note
		folderID   sql.NullString
		databaseID sql.NullString
		contentStr string
		pinnedInt  int
		inEnt      sql.NullInt64
		inStage    sql.NullInt64
		hidAt      sql.NullInt64
		delAt      sql.NullInt64
	)
	if err := rows.Scan(
		&n.ID, &folderID, &databaseID, &n.Title, &contentStr, &n.PlainText, &n.Excerpt,
		&n.CoverBlobHash, &pinnedInt, &n.InboxState, &inEnt, &inStage, &n.CreatedAt, &n.UpdatedAt, &hidAt, &delAt,
	); err != nil {
		return model.Note{}, err
	}
	n.FolderID = nullStrPtr(folderID)
	n.DatabaseID = nullStrPtr(databaseID)
	n.ContentJSON = json.RawMessage(contentStr)
	n.Pinned = model.FlexBool(pinnedInt != 0)
	n.InboxEnteredAt = nullInt64Ptr(inEnt)
	n.InboxStageChangedAt = nullInt64Ptr(inStage)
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
		SELECT id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, element_count, attached_note_ids_json, created_at, updated_at, hidden_at, deleted_at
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
			element_count,
			attached_note_ids_json,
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
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return []string{}
	}
	out := make([]string, 0)
	var ids []string
	if err := json.Unmarshal([]byte(trimmed), &ids); err != nil {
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

func summarizeWhiteboardScene(raw []byte) (int, []string, string) {
	if len(raw) == 0 {
		return 0, []string{}, "[]"
	}
	var env struct {
		Elements []json.RawMessage `json:"elements"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, []string{}, "[]"
	}
	elemCount := len(env.Elements)
	if elemCount == 0 {
		return 0, []string{}, "[]"
	}
	var (
		ids  []string
		seen map[string]struct{}
	)
	for _, rawEl := range env.Elements {
		if !bytes.Contains(rawEl, []byte("noteCard")) && !bytes.Contains(rawEl, []byte(`\u`)) {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(rawEl, &m); err != nil || m == nil {
			continue
		}
		t, _ := m["type"].(string)
		if t != "noteCard" {
			continue
		}
		nid, _ := m["noteId"].(string)
		id := strings.TrimSpace(nid)
		if id == "" {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{}, 4)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return elemCount, []string{}, "[]"
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return elemCount, ids, "[]"
	}
	return elemCount, ids, string(encoded)
}

func getWhiteboard(ctx context.Context, q queryable, id string) (*model.Whiteboard, error) {
	var (
		wb           model.Whiteboard
		folderID     sql.NullString
		sceneStr     string
		pinnedInt    int
		embeddedInt  int
		elemCount    int
		attachedJSON string
		hidAt        sql.NullInt64
		delAt        sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded, element_count, attached_note_ids_json, created_at, updated_at, hidden_at, deleted_at
		FROM whiteboards
		WHERE id = ?
	`, id).Scan(
		&wb.ID, &folderID, &wb.Title, &sceneStr, &wb.ThumbnailSVG,
		&pinnedInt, &embeddedInt, &elemCount, &attachedJSON, &wb.CreatedAt, &wb.UpdatedAt, &hidAt, &delAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hydrateWhiteboardFields(&wb, folderID, sceneStr, pinnedInt, embeddedInt, elemCount, attachedJSON, hidAt, delAt)
	return &wb, nil
}

func scanWhiteboardRow(rows *sql.Rows) (model.Whiteboard, error) {
	var (
		wb           model.Whiteboard
		folderID     sql.NullString
		sceneStr     string
		pinnedInt    int
		embeddedInt  int
		elemCount    int
		attachedJSON string
		hidAt        sql.NullInt64
		delAt        sql.NullInt64
	)
	if err := rows.Scan(
		&wb.ID, &folderID, &wb.Title, &sceneStr, &wb.ThumbnailSVG,
		&pinnedInt, &embeddedInt, &elemCount, &attachedJSON, &wb.CreatedAt, &wb.UpdatedAt, &hidAt, &delAt,
	); err != nil {
		return model.Whiteboard{}, err
	}
	hydrateWhiteboardFields(&wb, folderID, sceneStr, pinnedInt, embeddedInt, elemCount, attachedJSON, hidAt, delAt)
	return wb, nil
}

func hydrateWhiteboardFields(wb *model.Whiteboard, folderID sql.NullString, sceneStr string, pinnedInt, embeddedInt, elemCount int, attachedJSON string, hidAt, delAt sql.NullInt64) {
	if strings.TrimSpace(sceneStr) == "" {
		sceneStr = model.DefaultWhiteboardSceneJSON
	}
	wb.FolderID = nullStrPtr(folderID)
	wb.SceneJSON = json.RawMessage(sceneStr)
	wb.Pinned = pinnedInt != 0
	wb.IsEmbedded = embeddedInt != 0
	wb.ElementCount = elemCount
	wb.AttachedNoteIDs = parseAttachedNoteIDsJSON(attachedJSON)
	wb.HiddenAt = nullInt64Ptr(hidAt)
	wb.Hidden = wb.HiddenAt != nil
	wb.EffectiveHidden = wb.Hidden
	wb.DeletedAt = nullInt64Ptr(delAt)
}

func hasCasedNonASCII(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf && unicode.ToLower(r) != unicode.ToUpper(r) {
			return true
		}
	}
	return false
}

type pmLinkProbeNode struct {
	Type    string            `json:"type"`
	Attrs   map[string]any    `json:"attrs"`
	Content []pmLinkProbeNode `json:"content"`
}

func contentHasUnresolvedNoteLinks(contentStr string) bool {
	if !strings.Contains(contentStr, `"noteLink"`) {
		return false
	}
	var root pmLinkProbeNode
	if err := json.Unmarshal([]byte(contentStr), &root); err != nil {
		// Conservative fallback on malformed JSON so no unresolved link can be missed.
		return true
	}
	var walk func(n *pmLinkProbeNode) bool
	walk = func(n *pmLinkProbeNode) bool {
		if n.Type == "codeBlock" {
			return false
		}
		if n.Type == "noteLink" {
			targetID, _ := n.Attrs["targetId"].(string)
			if strings.TrimSpace(targetID) == "" {
				rawTarget, _ := n.Attrs["rawTarget"].(string)
				label, _ := n.Attrs["label"].(string)
				if strings.TrimSpace(rawTarget) != "" || strings.TrimSpace(label) != "" {
					return true
				}
			}
			return false
		}
		for i := range n.Content {
			if walk(&n.Content[i]) {
				return true
			}
		}
		return false
	}
	return walk(&root)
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

func contentHasHTMLBlock(contentStr string) bool {
	return strings.Contains(contentStr, `"htmlBlock"`)
}

// HasVisibleHTMLBlocks reports whether at least one active, effectively-visible note contains an
// htmlBlock. Excludes soft-deleted notes, directly hidden notes, and notes inside hidden folders
// (including nested subfolders) or hidden databases. Runs on the read-only SQLite pool via
// partial index idx_notes_has_html_block without reading content_json.
func (s *SQLStore) HasVisibleHTMLBlocks(ctx context.Context) (bool, error) {
	var one int
	err := s.readDB(ctx).QueryRowContext(
		ctx,
		`WITH RECURSIVE hidden_folders(id) AS (
			SELECT id FROM folders WHERE hidden_at IS NOT NULL
			UNION ALL
			SELECT f.id FROM folders f JOIN hidden_folders hf ON f.parent_id = hf.id
		)
		SELECT 1 FROM notes
		WHERE has_html_block = 1
		  AND deleted_at IS NULL
		  AND hidden_at IS NULL
		  AND (folder_id IS NULL OR folder_id NOT IN (SELECT id FROM hidden_folders))
		  AND (database_id IS NULL OR database_id NOT IN (
		      SELECT id FROM databases WHERE hidden_at IS NOT NULL OR folder_id IN (SELECT id FROM hidden_folders)
		  ))
		LIMIT 1`,
	).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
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
