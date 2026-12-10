-- +goose NO TRANSACTION
-- +goose Up

-- Phase C1 storage layout, external-content FTS5, materialized has_html_block flag, and covering indexes.
-- Note: NO TRANSACTION allows PRAGMA foreign_keys = OFF to take effect before opening BEGIN IMMEDIATE on
-- goose's dedicated migration connection.
-- Cold wide TEXT columns are ordered at the end of each row (smaller cold column immediately before the
-- largest JSON blob: plain_text before content_json; thumbnail_svg before scene_json) so metadata-only
-- scans skip overflow pages entirely, and plain_text / thumbnail_svg reads skip JSON blob overflow chains.
-- External-content notes_fts keys directly off notes.fts_rowid (explicit INTEGER PRIMARY KEY, VACUUM-stable),
-- eliminating notes_fts_content duplication and the notes_fts_map indirection table. Callers performing
-- INSERT OR REPLACE / UPDATE OR REPLACE on notes must enable PRAGMA recursive_triggers = ON (configured in
-- sqlite.BuildWriterDSN) so trg_notes_fts_delete fires for evicted rows; ON CONFLICT (id) DO UPDATE is safe
-- regardless of recursive_triggers.

PRAGMA foreign_keys = OFF;
BEGIN IMMEDIATE;

-- Drop legacy contentful FTS5 artifacts before rebuilding notes.
DROP TRIGGER IF EXISTS trg_notes_fts_delete;
DROP TRIGGER IF EXISTS trg_notes_fts_update;
DROP TRIGGER IF EXISTS trg_notes_fts_insert;
DROP TABLE IF EXISTS notes_fts;
DROP TABLE IF EXISTS notes_fts_map;

-- 1. Rebuild notes: explicit VACUUM-stable fts_rowid, materialized has_html_block, trailing cold columns.
CREATE TABLE notes_new (
    fts_rowid            INTEGER PRIMARY KEY,
    id                   TEXT    NOT NULL UNIQUE,
    folder_id            TEXT,
    database_id          TEXT,
    title                TEXT    NOT NULL DEFAULT '',
    excerpt              TEXT    NOT NULL DEFAULT '',
    cover_blob_hash      TEXT    NOT NULL DEFAULT '',
    pinned               INTEGER NOT NULL DEFAULT 0,
    has_unresolved_links INTEGER NOT NULL DEFAULT 0,
    has_html_block       INTEGER NOT NULL DEFAULT 0,
    created_at           BIGINT  NOT NULL,
    updated_at           BIGINT  NOT NULL,
    hidden_at            INTEGER,
    deleted_at           BIGINT,
    plain_text           TEXT    NOT NULL DEFAULT '',
    content_json         TEXT    NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}',
    CHECK (NOT (folder_id IS NOT NULL AND database_id IS NOT NULL))
);

INSERT INTO notes_new (
    id, folder_id, database_id, title, excerpt, cover_blob_hash,
    pinned, has_unresolved_links, has_html_block,
    created_at, updated_at, hidden_at, deleted_at,
    plain_text, content_json
)
SELECT
    id, folder_id, database_id, title, excerpt, cover_blob_hash,
    pinned, has_unresolved_links,
    CASE WHEN instr(content_json, '"htmlBlock"') > 0 THEN 1 ELSE 0 END,
    created_at, updated_at, hidden_at, deleted_at,
    plain_text, content_json
FROM notes
ORDER BY rowid ASC;

DROP TABLE notes;
ALTER TABLE notes_new RENAME TO notes;

CREATE INDEX idx_notes_folder_del       ON notes(folder_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_db_del           ON notes(database_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_updated          ON notes(deleted_at, updated_at DESC);
CREATE INDEX idx_notes_hidden           ON notes(hidden_at);
CREATE INDEX idx_notes_updated_all      ON notes(updated_at DESC, id DESC);
CREATE INDEX idx_notes_unresolved_links ON notes(has_unresolved_links) WHERE has_unresolved_links = 1 AND deleted_at IS NULL;
CREATE INDEX idx_notes_has_html_block   ON notes(has_html_block, id, folder_id, database_id) WHERE has_html_block = 1 AND deleted_at IS NULL AND hidden_at IS NULL;
CREATE INDEX idx_notes_id_deleted       ON notes(id, deleted_at);

-- Recreate notes_fts as an external-content trigram index backed by notes.fts_rowid.
CREATE VIRTUAL TABLE notes_fts USING fts5(
    title,
    plain_text,
    content='notes',
    content_rowid='fts_rowid',
    tokenize='trigram case_sensitive 0'
);

INSERT INTO notes_fts(notes_fts) VALUES('rebuild');

-- +goose StatementBegin
CREATE TRIGGER trg_notes_fts_insert
AFTER INSERT ON notes
BEGIN
    INSERT INTO notes_fts(rowid, title, plain_text)
    VALUES(NEW.fts_rowid, NEW.title, NEW.plain_text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_notes_fts_update
AFTER UPDATE OF fts_rowid, title, plain_text ON notes
WHEN OLD.fts_rowid IS NOT NEW.fts_rowid OR OLD.title IS NOT NEW.title OR OLD.plain_text IS NOT NEW.plain_text
BEGIN
    INSERT INTO notes_fts(notes_fts, rowid, title, plain_text)
    VALUES('delete', OLD.fts_rowid, OLD.title, OLD.plain_text);
    INSERT INTO notes_fts(rowid, title, plain_text)
    VALUES(NEW.fts_rowid, NEW.title, NEW.plain_text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_notes_fts_delete
AFTER DELETE ON notes
BEGIN
    INSERT INTO notes_fts(notes_fts, rowid, title, plain_text)
    VALUES('delete', OLD.fts_rowid, OLD.title, OLD.plain_text);
END;
-- +goose StatementEnd

-- 2. Rebuild whiteboards: move thumbnail_svg and scene_json to the end of each row.
CREATE TABLE whiteboards_new (
    id                     TEXT    PRIMARY KEY,
    folder_id              TEXT    NULL,
    title                  TEXT    NOT NULL DEFAULT '',
    pinned                 INTEGER NOT NULL DEFAULT 0,
    is_embedded            INTEGER NOT NULL DEFAULT 0,
    element_count          INTEGER NOT NULL DEFAULT 0,
    attached_note_ids_json TEXT    NOT NULL DEFAULT '[]',
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    hidden_at              INTEGER,
    deleted_at             INTEGER NULL,
    thumbnail_svg          TEXT    NOT NULL DEFAULT '',
    scene_json             TEXT    NOT NULL DEFAULT '{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[]}'
);

INSERT INTO whiteboards_new (
    id, folder_id, title, pinned, is_embedded, element_count, attached_note_ids_json,
    created_at, updated_at, hidden_at, deleted_at, thumbnail_svg, scene_json
)
SELECT
    id, folder_id, title, pinned, is_embedded, element_count, attached_note_ids_json,
    created_at, updated_at, hidden_at, deleted_at, thumbnail_svg, scene_json
FROM whiteboards;

DROP TABLE whiteboards;
ALTER TABLE whiteboards_new RENAME TO whiteboards;

-- idx_whiteboards_deleted is omitted because idx_whiteboards_del_emb_upd already has deleted_at as its leading column.
-- idx_whiteboards_updated is retained for unfiltered ORDER BY updated_at DESC queries (includeDeleted=true, includeEmbedded=true).
CREATE INDEX idx_whiteboards_folder         ON whiteboards(folder_id);
CREATE INDEX idx_whiteboards_folder_deleted ON whiteboards(folder_id, deleted_at);
CREATE INDEX idx_whiteboards_updated        ON whiteboards(updated_at DESC);
CREATE INDEX idx_whiteboards_hidden         ON whiteboards(hidden_at);
CREATE INDEX idx_whiteboards_del_emb_upd    ON whiteboards(deleted_at, is_embedded, updated_at DESC, id DESC);

-- 3. Rebuild note_revisions: move plain_text and content_json to the end of each row.
CREATE TABLE note_revisions_new (
    id           TEXT   PRIMARY KEY,
    note_id      TEXT   NOT NULL,
    title        TEXT   NOT NULL DEFAULT '',
    reason       TEXT   NOT NULL DEFAULT 'auto',
    created_at   BIGINT NOT NULL,
    plain_text   TEXT   NOT NULL DEFAULT '',
    content_json TEXT   NOT NULL
);

INSERT INTO note_revisions_new (
    id, note_id, title, reason, created_at, plain_text, content_json
)
SELECT
    id, note_id, title, reason, created_at, plain_text, content_json
FROM note_revisions;

DROP TABLE note_revisions;
ALTER TABLE note_revisions_new RENAME TO note_revisions;

CREATE INDEX idx_note_revisions_note ON note_revisions(note_id, created_at DESC);

-- 4. Rebuild templates: move content_json to the end of each row.
CREATE TABLE templates_new (
    id              TEXT    PRIMARY KEY,
    database_id     TEXT,
    is_default      INTEGER NOT NULL DEFAULT 0,
    name            TEXT    NOT NULL,
    icon            TEXT    NOT NULL DEFAULT '',
    description     TEXT    NOT NULL DEFAULT '',
    scope           TEXT    NOT NULL DEFAULT 'any',
    title_pattern   TEXT    NOT NULL DEFAULT '',
    tags_json       TEXT    NOT NULL DEFAULT '[]',
    properties_json TEXT    NOT NULL DEFAULT '{}',
    sort_order      TEXT    NOT NULL DEFAULT '',
    created_at      BIGINT  NOT NULL,
    updated_at      BIGINT  NOT NULL,
    deleted_at      BIGINT,
    content_json    TEXT    NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}'
);

INSERT INTO templates_new (
    id, database_id, is_default, name, icon, description, scope, title_pattern,
    tags_json, properties_json, sort_order, created_at, updated_at, deleted_at, content_json
)
SELECT
    id, database_id, is_default, name, icon, description, scope, title_pattern,
    tags_json, properties_json, sort_order, created_at, updated_at, deleted_at, content_json
FROM templates;

DROP TABLE templates;
ALTER TABLE templates_new RENAME TO templates;

CREATE INDEX idx_templates_scope    ON templates(deleted_at, scope, sort_order);
CREATE INDEX idx_templates_database ON templates(database_id, deleted_at, sort_order);

-- 5. Covering indexes on note_links and note_property_values.
CREATE INDEX IF NOT EXISTS idx_note_links_target_source ON note_links(target_note_id, source_note_id);
CREATE INDEX IF NOT EXISTS idx_npv_active_prop_note_val ON note_property_values(property_id, note_id, value_json) WHERE deleted_at IS NULL;

PRAGMA foreign_key_check;
COMMIT;
PRAGMA foreign_keys = ON;

-- +goose Down

PRAGMA foreign_keys = OFF;
BEGIN IMMEDIATE;

DROP INDEX IF EXISTS idx_npv_active_prop_note_val;
DROP INDEX IF EXISTS idx_note_links_target_source;

DROP TRIGGER IF EXISTS trg_notes_fts_delete;
DROP TRIGGER IF EXISTS trg_notes_fts_update;
DROP TRIGGER IF EXISTS trg_notes_fts_insert;
DROP TABLE IF EXISTS notes_fts;

-- 1. Restore notes to migration 00012 schema.
CREATE TABLE notes_old (
    id                   TEXT    PRIMARY KEY,
    folder_id            TEXT,
    database_id          TEXT,
    title                TEXT    NOT NULL DEFAULT '',
    content_json         TEXT    NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}',
    plain_text           TEXT    NOT NULL DEFAULT '',
    excerpt              TEXT    NOT NULL DEFAULT '',
    cover_blob_hash      TEXT    NOT NULL DEFAULT '',
    pinned               INTEGER NOT NULL DEFAULT 0,
    created_at           BIGINT  NOT NULL,
    updated_at           BIGINT  NOT NULL,
    deleted_at           BIGINT,
    hidden_at            INTEGER,
    has_unresolved_links INTEGER NOT NULL DEFAULT 0,
    CHECK (NOT (folder_id IS NOT NULL AND database_id IS NOT NULL))
);

INSERT INTO notes_old (
    id, folder_id, database_id, title, content_json, plain_text, excerpt,
    cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links
)
SELECT
    id, folder_id, database_id, title, content_json, plain_text, excerpt,
    cover_blob_hash, pinned, created_at, updated_at, deleted_at, hidden_at, has_unresolved_links
FROM notes
ORDER BY fts_rowid ASC;

DROP TABLE notes;
ALTER TABLE notes_old RENAME TO notes;

CREATE INDEX idx_notes_folder_del       ON notes(folder_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_db_del           ON notes(database_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_updated          ON notes(deleted_at, updated_at DESC);
CREATE INDEX idx_notes_hidden           ON notes(hidden_at);
CREATE INDEX idx_notes_updated_all      ON notes(updated_at DESC, id DESC);
CREATE INDEX idx_notes_unresolved_links ON notes(has_unresolved_links) WHERE has_unresolved_links = 1 AND deleted_at IS NULL;

-- Restore migration 00011 contentful notes_fts, notes_fts_map, and triggers.
CREATE TABLE notes_fts_map (
    fts_rowid INTEGER PRIMARY KEY,
    note_id   TEXT    NOT NULL UNIQUE
);

CREATE VIRTUAL TABLE notes_fts USING fts5(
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
CREATE TRIGGER trg_notes_fts_insert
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
CREATE TRIGGER trg_notes_fts_update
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
CREATE TRIGGER trg_notes_fts_delete
AFTER DELETE ON notes
BEGIN
    DELETE FROM notes_fts WHERE rowid IN (SELECT fts_rowid FROM notes_fts_map WHERE note_id = OLD.id);
    DELETE FROM notes_fts_map WHERE note_id = OLD.id;
END;
-- +goose StatementEnd

-- 2. Restore whiteboards to migration 00012 schema.
CREATE TABLE whiteboards_old (
    id                     TEXT    PRIMARY KEY,
    folder_id              TEXT    NULL,
    title                  TEXT    NOT NULL DEFAULT '',
    scene_json             TEXT    NOT NULL DEFAULT '{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[]}',
    thumbnail_svg          TEXT    NOT NULL DEFAULT '',
    pinned                 INTEGER NOT NULL DEFAULT 0,
    is_embedded            INTEGER NOT NULL DEFAULT 0,
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    deleted_at             INTEGER NULL,
    hidden_at              INTEGER,
    element_count          INTEGER NOT NULL DEFAULT 0,
    attached_note_ids_json TEXT    NOT NULL DEFAULT '[]'
);

INSERT INTO whiteboards_old (
    id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded,
    created_at, updated_at, deleted_at, hidden_at, element_count, attached_note_ids_json
)
SELECT
    id, folder_id, title, scene_json, thumbnail_svg, pinned, is_embedded,
    created_at, updated_at, deleted_at, hidden_at, element_count, attached_note_ids_json
FROM whiteboards;

DROP TABLE whiteboards;
ALTER TABLE whiteboards_old RENAME TO whiteboards;

CREATE INDEX idx_whiteboards_folder      ON whiteboards(folder_id);
CREATE INDEX idx_whiteboards_updated     ON whiteboards(updated_at DESC);
CREATE INDEX idx_whiteboards_deleted     ON whiteboards(deleted_at);
CREATE INDEX idx_whiteboards_hidden      ON whiteboards(hidden_at);
CREATE INDEX idx_whiteboards_del_emb_upd ON whiteboards(deleted_at, is_embedded, updated_at DESC, id DESC);

-- 3. Restore note_revisions to migration 00012 schema.
CREATE TABLE note_revisions_old (
    id           TEXT   PRIMARY KEY,
    note_id      TEXT   NOT NULL,
    title        TEXT   NOT NULL DEFAULT '',
    content_json TEXT   NOT NULL,
    plain_text   TEXT   NOT NULL DEFAULT '',
    reason       TEXT   NOT NULL DEFAULT 'auto',
    created_at   BIGINT NOT NULL
);

INSERT INTO note_revisions_old (
    id, note_id, title, content_json, plain_text, reason, created_at
)
SELECT
    id, note_id, title, content_json, plain_text, reason, created_at
FROM note_revisions;

DROP TABLE note_revisions;
ALTER TABLE note_revisions_old RENAME TO note_revisions;

CREATE INDEX idx_note_revisions_note ON note_revisions(note_id, created_at DESC);

-- 4. Restore templates to migration 00012 schema.
CREATE TABLE templates_old (
    id              TEXT    PRIMARY KEY,
    name            TEXT    NOT NULL,
    icon            TEXT    NOT NULL DEFAULT '',
    description     TEXT    NOT NULL DEFAULT '',
    scope           TEXT    NOT NULL DEFAULT 'any',
    title_pattern   TEXT    NOT NULL DEFAULT '',
    content_json    TEXT    NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}',
    tags_json       TEXT    NOT NULL DEFAULT '[]',
    properties_json TEXT    NOT NULL DEFAULT '{}',
    sort_order      TEXT    NOT NULL DEFAULT '',
    created_at      BIGINT  NOT NULL,
    updated_at      BIGINT  NOT NULL,
    deleted_at      BIGINT,
    database_id     TEXT,
    is_default      INTEGER NOT NULL DEFAULT 0
);

INSERT INTO templates_old (
    id, name, icon, description, scope, title_pattern, content_json,
    tags_json, properties_json, sort_order, created_at, updated_at, deleted_at,
    database_id, is_default
)
SELECT
    id, name, icon, description, scope, title_pattern, content_json,
    tags_json, properties_json, sort_order, created_at, updated_at, deleted_at,
    database_id, is_default
FROM templates;

DROP TABLE templates;
ALTER TABLE templates_old RENAME TO templates;

CREATE INDEX idx_templates_scope    ON templates(deleted_at, scope, sort_order);
CREATE INDEX idx_templates_database ON templates(database_id, deleted_at, sort_order);

PRAGMA foreign_key_check;
COMMIT;
PRAGMA foreign_keys = ON;
