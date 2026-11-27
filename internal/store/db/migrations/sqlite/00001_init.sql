-- +goose Up

CREATE TABLE folders (
    id         TEXT   PRIMARY KEY,
    parent_id  TEXT,
    name       TEXT   NOT NULL DEFAULT '',
    icon       TEXT   NOT NULL DEFAULT '',
    sort_order TEXT   NOT NULL DEFAULT 'a0',
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    deleted_at BIGINT,
    CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE INDEX idx_folders_parent ON folders(parent_id, deleted_at, sort_order);

CREATE TABLE databases (
    id          TEXT   PRIMARY KEY,
    name        TEXT   NOT NULL,
    icon        TEXT   NOT NULL DEFAULT '',
    description TEXT   NOT NULL DEFAULT '',
    sort_order  TEXT   NOT NULL DEFAULT 'a0',
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL,
    deleted_at  BIGINT
);

CREATE TABLE property_definitions (
    id          TEXT   PRIMARY KEY,
    database_id TEXT,
    name        TEXT   NOT NULL,
    type        TEXT   NOT NULL,
    config_json TEXT   NOT NULL DEFAULT '{}',
    sort_order  TEXT   NOT NULL DEFAULT 'a0',
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL,
    deleted_at  BIGINT
);
CREATE INDEX idx_prop_defs_db ON property_definitions(database_id, sort_order);

CREATE TABLE notes (
    id              TEXT    PRIMARY KEY,
    folder_id       TEXT,
    database_id     TEXT,
    title           TEXT    NOT NULL DEFAULT '',
    content_json    TEXT    NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}',
    plain_text      TEXT    NOT NULL DEFAULT '',
    excerpt         TEXT    NOT NULL DEFAULT '',
    cover_blob_hash TEXT    NOT NULL DEFAULT '',
    pinned          INTEGER NOT NULL DEFAULT 0,
    created_at      BIGINT  NOT NULL,
    updated_at      BIGINT  NOT NULL,
    deleted_at      BIGINT,
    CHECK (NOT (folder_id IS NOT NULL AND database_id IS NOT NULL))
);
CREATE INDEX idx_notes_folder_del ON notes(folder_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_db_del     ON notes(database_id, deleted_at, updated_at DESC);
CREATE INDEX idx_notes_updated    ON notes(deleted_at, updated_at DESC);

CREATE TABLE note_property_values (
    note_id     TEXT   NOT NULL,
    property_id TEXT   NOT NULL,
    value_type  TEXT   NOT NULL,
    value_json  TEXT   NOT NULL,
    updated_at  BIGINT NOT NULL,
    deleted_at  BIGINT,
    PRIMARY KEY (note_id, property_id)
);
CREATE INDEX idx_prop_vals_prop ON note_property_values(property_id);

CREATE TABLE views (
    id                 TEXT   PRIMARY KEY,
    database_id        TEXT,
    name               TEXT   NOT NULL,
    view_type          TEXT   NOT NULL,
    filter_json        TEXT   NOT NULL DEFAULT '{}',
    sort_json          TEXT   NOT NULL DEFAULT '[]',
    visible_props_json TEXT   NOT NULL DEFAULT '[]',
    sort_order         TEXT   NOT NULL DEFAULT 'a0',
    created_at         BIGINT NOT NULL,
    updated_at         BIGINT NOT NULL,
    deleted_at         BIGINT
);
CREATE INDEX idx_views_db ON views(database_id, sort_order);

CREATE TABLE blobs (
    sha256     TEXT   PRIMARY KEY,
    object_key TEXT   NOT NULL,
    size_bytes BIGINT NOT NULL,
    mime_type  TEXT   NOT NULL,
    width      INTEGER,
    height     INTEGER,
    created_at BIGINT NOT NULL
);

-- +goose Down

DROP TABLE IF EXISTS blobs;
DROP TABLE IF EXISTS views;
DROP TABLE IF EXISTS note_property_values;
DROP TABLE IF EXISTS notes;
DROP TABLE IF EXISTS property_definitions;
DROP TABLE IF EXISTS databases;
DROP TABLE IF EXISTS folders;
