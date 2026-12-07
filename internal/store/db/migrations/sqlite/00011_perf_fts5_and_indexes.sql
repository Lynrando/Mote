-- +goose Up

-- Composite covering/ordering indexes for hot read paths.
-- Note: idx_note_links_target(target_note_id) exists in 00003_note_links.sql (target_note_id is NOT NULL),
-- and idx_note_revisions_note(note_id, created_at DESC) exists in 00004_revisions.sql.
CREATE INDEX IF NOT EXISTS idx_notes_updated_all ON notes(updated_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_whiteboards_del_emb_upd ON whiteboards(deleted_at, is_embedded, updated_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_comment_threads_del_note ON comment_threads(deleted_at, note_id);

-- Materialized unresolved wikilink flag on notes (unresolved noteLink nodes live inside content_json
-- with empty/null targetId and are not inserted into note_links).
-- Conservative backfill ensures zero false negatives on upgraded databases; UpsertNote maintains exact state.
ALTER TABLE notes ADD COLUMN has_unresolved_links INTEGER NOT NULL DEFAULT 0;
UPDATE notes SET has_unresolved_links = 1 WHERE instr(content_json, '"noteLink"') > 0;
CREATE INDEX IF NOT EXISTS idx_notes_unresolved_links ON notes(has_unresolved_links) WHERE has_unresolved_links = 1 AND deleted_at IS NULL;

-- Materialized summary columns on whiteboards so ListWhiteboardSummaries never runs json_each/json_array_length per query.
ALTER TABLE whiteboards ADD COLUMN element_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE whiteboards ADD COLUMN attached_note_ids_json TEXT NOT NULL DEFAULT '[]';

UPDATE whiteboards
SET
    element_count = CASE
        WHEN json_valid(scene_json) AND json_type(scene_json, '$.elements') = 'array'
        THEN json_array_length(scene_json, '$.elements')
        ELSE 0
    END,
    attached_note_ids_json = CASE
        WHEN json_valid(scene_json) AND json_type(scene_json, '$.elements') = 'array'
        THEN COALESCE((
            SELECT json_group_array(trim(json_extract(je.value, '$.noteId')))
            FROM json_each(whiteboards.scene_json, '$.elements') AS je
            WHERE json_extract(je.value, '$.type') = 'noteCard'
              AND json_type(je.value, '$.noteId') = 'text'
              AND trim(json_extract(je.value, '$.noteId')) != ''
        ), '[]')
        ELSE '[]'
    END;

-- FTS5 trigram virtual table for fast case-insensitive substring search (English + CJK >= 3 runes).
-- notes_fts_map gives every note_id a VACUUM-stable INTEGER PRIMARY KEY so trigger deletes/updates
-- run in O(log N) instead of scanning the UNINDEXED note_id column in notes_fts.
CREATE TABLE IF NOT EXISTS notes_fts_map (
    fts_rowid INTEGER PRIMARY KEY,
    note_id   TEXT    NOT NULL UNIQUE
);

CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
    note_id UNINDEXED,
    title,
    plain_text,
    tokenize='trigram case_sensitive 0'
);

INSERT OR IGNORE INTO notes_fts_map(note_id)
SELECT id FROM notes;

INSERT INTO notes_fts(rowid, note_id, title, plain_text)
SELECT m.fts_rowid, n.id, n.title, n.plain_text
FROM notes n
INNER JOIN notes_fts_map m ON m.note_id = n.id;

-- +goose StatementBegin
CREATE TRIGGER IF NOT EXISTS trg_notes_fts_insert
AFTER INSERT ON notes
BEGIN
    DELETE FROM notes_fts WHERE rowid IN (SELECT fts_rowid FROM notes_fts_map WHERE note_id = NEW.id);
    INSERT INTO notes_fts_map(note_id)
    SELECT NEW.id
    WHERE NOT EXISTS (SELECT 1 FROM notes_fts_map WHERE note_id = NEW.id);
    INSERT INTO notes_fts(rowid, note_id, title, plain_text)
    SELECT fts_rowid, NEW.id, NEW.title, NEW.plain_text
    FROM notes_fts_map
    WHERE note_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER IF NOT EXISTS trg_notes_fts_update
AFTER UPDATE OF id, title, plain_text ON notes
WHEN OLD.id IS NOT NEW.id OR OLD.title IS NOT NEW.title OR OLD.plain_text IS NOT NEW.plain_text
BEGIN
    DELETE FROM notes_fts WHERE rowid IN (SELECT fts_rowid FROM notes_fts_map WHERE note_id = OLD.id);
    DELETE FROM notes_fts WHERE OLD.id IS NOT NEW.id AND rowid IN (SELECT fts_rowid FROM notes_fts_map WHERE note_id = NEW.id);
    DELETE FROM notes_fts_map WHERE OLD.id IS NOT NEW.id AND note_id = OLD.id;
    INSERT INTO notes_fts_map(note_id)
    SELECT NEW.id
    WHERE NOT EXISTS (SELECT 1 FROM notes_fts_map WHERE note_id = NEW.id);
    INSERT INTO notes_fts(rowid, note_id, title, plain_text)
    SELECT fts_rowid, NEW.id, NEW.title, NEW.plain_text
    FROM notes_fts_map
    WHERE note_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER IF NOT EXISTS trg_notes_fts_delete
AFTER DELETE ON notes
BEGIN
    DELETE FROM notes_fts WHERE rowid IN (SELECT fts_rowid FROM notes_fts_map WHERE note_id = OLD.id);
    DELETE FROM notes_fts_map WHERE note_id = OLD.id;
END;
-- +goose StatementEnd

-- +goose Down

DROP TRIGGER IF EXISTS trg_notes_fts_delete;
DROP TRIGGER IF EXISTS trg_notes_fts_update;
DROP TRIGGER IF EXISTS trg_notes_fts_insert;
DROP TABLE IF EXISTS notes_fts;
DROP TABLE IF EXISTS notes_fts_map;
DROP INDEX IF EXISTS idx_notes_unresolved_links;
DROP INDEX IF EXISTS idx_comment_threads_del_note;
DROP INDEX IF EXISTS idx_whiteboards_del_emb_upd;
DROP INDEX IF EXISTS idx_notes_updated_all;
ALTER TABLE whiteboards DROP COLUMN attached_note_ids_json;
ALTER TABLE whiteboards DROP COLUMN element_count;
ALTER TABLE notes DROP COLUMN has_unresolved_links;
