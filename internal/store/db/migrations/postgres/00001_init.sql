-- +goose Up

CREATE TABLE instance_meta (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    instance_id       TEXT    NOT NULL,
    min_available_seq BIGINT  NOT NULL DEFAULT 0,
    created_at        BIGINT  NOT NULL
);

CREATE TABLE sync_cursor (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    last_seq BIGINT  NOT NULL DEFAULT 0
);
INSERT INTO sync_cursor (id, last_seq) VALUES (1, 0) ON CONFLICT (id) DO NOTHING;

CREATE TABLE devices (
    id              TEXT   PRIMARY KEY,
    name            TEXT   NOT NULL,
    platform        TEXT   NOT NULL,
    token_hash      TEXT,
    last_pulled_seq BIGINT NOT NULL DEFAULT 0,
    last_seen_at    BIGINT NOT NULL,
    created_at      BIGINT NOT NULL,
    revoked_at      BIGINT
);

CREATE TABLE databases (
    id          TEXT   PRIMARY KEY,
    name        TEXT   NOT NULL,
    icon        TEXT   NOT NULL DEFAULT '',
    description TEXT   NOT NULL DEFAULT '',
    sort_order  TEXT   NOT NULL,
    created_at  BIGINT NOT NULL,
    updated_hlc TEXT   NOT NULL,
    deleted_at  BIGINT,
    deleted_hlc TEXT,
    server_seq  BIGINT NOT NULL
);
CREATE INDEX idx_databases_seq ON databases(server_seq);

CREATE TABLE folders (
    id          TEXT   PRIMARY KEY,
    parent_id   TEXT,
    name        TEXT   NOT NULL DEFAULT '',
    icon        TEXT   NOT NULL DEFAULT '',
    sort_order  TEXT   NOT NULL,
    created_at  BIGINT NOT NULL,
    updated_hlc TEXT   NOT NULL,
    parent_hlc  TEXT   NOT NULL DEFAULT '',
    name_hlc    TEXT   NOT NULL DEFAULT '',
    sort_hlc    TEXT   NOT NULL DEFAULT '',
    deleted_at  BIGINT,
    deleted_hlc TEXT,
    revived_hlc TEXT,
    server_seq  BIGINT NOT NULL,
    CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE INDEX idx_folders_parent ON folders(parent_id, deleted_at, sort_order);
CREATE INDEX idx_folders_seq    ON folders(server_seq);

CREATE TABLE property_definitions (
    id             TEXT    PRIMARY KEY,
    database_id    TEXT,
    name           TEXT    NOT NULL,
    type           TEXT    NOT NULL,
    config_json    TEXT    NOT NULL DEFAULT '{}',
    sort_order     TEXT    NOT NULL,
    schema_version INTEGER NOT NULL DEFAULT 1,
    created_at     BIGINT  NOT NULL,
    updated_hlc    TEXT    NOT NULL,
    deleted_at     BIGINT,
    deleted_hlc    TEXT,
    server_seq     BIGINT  NOT NULL
);
CREATE INDEX idx_prop_defs_db ON property_definitions(database_id, sort_order);

CREATE TABLE notes (
    id              TEXT    PRIMARY KEY,
    folder_id       TEXT,
    database_id     TEXT,
    placement_hlc   TEXT    NOT NULL DEFAULT '',
    title           TEXT    NOT NULL DEFAULT '',
    plain_text      TEXT    NOT NULL DEFAULT '',
    excerpt         TEXT    NOT NULL DEFAULT '',
    cover_blob_hash TEXT    NOT NULL DEFAULT '',
    pinned          INTEGER NOT NULL DEFAULT 0,
    created_at      BIGINT  NOT NULL,
    updated_hlc     TEXT    NOT NULL,
    title_hlc       TEXT    NOT NULL DEFAULT '',
    pinned_hlc      TEXT    NOT NULL DEFAULT '',
    projection_hlc  TEXT    NOT NULL DEFAULT '',
    deleted_at      BIGINT,
    deleted_hlc     TEXT,
    revived_hlc     TEXT,
    server_seq      BIGINT  NOT NULL,
    CHECK (NOT (folder_id IS NOT NULL AND database_id IS NOT NULL))
);
CREATE INDEX idx_notes_folder_del ON notes(folder_id, deleted_at);
CREATE INDEX idx_notes_db_del     ON notes(database_id, deleted_at);
CREATE INDEX idx_notes_seq        ON notes(server_seq);

CREATE TABLE note_crdt_updates (
    crdt_seq     BIGINT PRIMARY KEY,
    note_id      TEXT   NOT NULL,
    op_id        TEXT   NOT NULL UNIQUE,
    device_id    TEXT   NOT NULL,
    update_bytes BYTEA  NOT NULL,
    created_at   BIGINT NOT NULL
);
CREATE INDEX idx_crdt_updates_note_seq ON note_crdt_updates(note_id, crdt_seq);

CREATE TABLE note_snapshots (
    note_id         TEXT    NOT NULL,
    covers_seq      BIGINT  NOT NULL,
    snapshot_bytes  BYTEA   NOT NULL,
    state_vector    BYTEA   NOT NULL,
    snapshot_sha256 TEXT    NOT NULL,
    size_bytes      BIGINT  NOT NULL,
    prune_eligible  INTEGER NOT NULL DEFAULT 1,
    updated_at      BIGINT  NOT NULL,
    updated_by      TEXT    NOT NULL,
    PRIMARY KEY (note_id, covers_seq)
);
CREATE INDEX idx_note_snapshots_prune ON note_snapshots(prune_eligible, updated_at);

CREATE TABLE note_property_values (
    note_id     TEXT   NOT NULL,
    property_id TEXT   NOT NULL,
    value_type  TEXT   NOT NULL,
    value_json  TEXT   NOT NULL,
    updated_hlc TEXT   NOT NULL,
    deleted_at  BIGINT,
    server_seq  BIGINT NOT NULL,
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
    sort_order         TEXT   NOT NULL,
    created_at         BIGINT NOT NULL,
    updated_hlc        TEXT   NOT NULL,
    deleted_at         BIGINT,
    deleted_hlc        TEXT,
    server_seq         BIGINT NOT NULL
);
CREATE INDEX idx_views_db ON views(database_id, sort_order);

CREATE TABLE blobs (
    sha256         TEXT   PRIMARY KEY,
    storage_id     TEXT   NOT NULL,
    object_key     TEXT   NOT NULL,
    size_bytes     BIGINT NOT NULL,
    mime_type      TEXT   NOT NULL,
    width          INTEGER,
    height         INTEGER,
    state          TEXT   NOT NULL DEFAULT 'ready',
    gc_eligible_at BIGINT,
    created_at     BIGINT NOT NULL
);
CREATE INDEX idx_blobs_gc      ON blobs(state, gc_eligible_at);
CREATE INDEX idx_blobs_storage ON blobs(storage_id);

CREATE TABLE blob_refs (
    note_id     TEXT   NOT NULL,
    blob_sha256 TEXT   NOT NULL,
    updated_at  BIGINT NOT NULL,
    deleted_at  BIGINT,
    PRIMARY KEY (note_id, blob_sha256)
);
CREATE INDEX idx_blob_refs_sha ON blob_refs(blob_sha256, deleted_at);

CREATE TABLE sync_events (
    server_seq   BIGINT PRIMARY KEY,
    kind         TEXT   NOT NULL,
    entity_type  TEXT   NOT NULL,
    entity_id    TEXT   NOT NULL,
    hlc          TEXT   NOT NULL DEFAULT '',
    device_id    TEXT   NOT NULL,
    payload_json TEXT   NOT NULL,
    created_at   BIGINT NOT NULL
);
CREATE INDEX idx_sync_events_created ON sync_events(created_at);

CREATE TABLE applied_ops (
    op_id      TEXT   PRIMARY KEY,
    server_seq BIGINT NOT NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX idx_applied_ops_created ON applied_ops(created_at);

-- +goose Down

DROP TABLE IF EXISTS applied_ops;
DROP TABLE IF EXISTS sync_events;
DROP TABLE IF EXISTS blob_refs;
DROP TABLE IF EXISTS blobs;
DROP TABLE IF EXISTS views;
DROP TABLE IF EXISTS note_property_values;
DROP TABLE IF EXISTS note_snapshots;
DROP TABLE IF EXISTS note_crdt_updates;
DROP TABLE IF EXISTS notes;
DROP TABLE IF EXISTS property_definitions;
DROP TABLE IF EXISTS folders;
DROP TABLE IF EXISTS databases;
DROP TABLE IF EXISTS devices;
DROP TABLE IF EXISTS sync_cursor;
DROP TABLE IF EXISTS instance_meta;
