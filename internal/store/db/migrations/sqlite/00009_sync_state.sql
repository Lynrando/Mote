-- +goose Up

CREATE TABLE IF NOT EXISTS sync_outbox (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    hlc          TEXT    NOT NULL,
    entity_type  TEXT    NOT NULL,
    entity_id    TEXT    NOT NULL,
    op_type      TEXT    NOT NULL,
    base_hlc     TEXT    NOT NULL DEFAULT '',
    payload_json TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_sync_outbox_entity ON sync_outbox(entity_type, entity_id);

CREATE TABLE IF NOT EXISTS sync_entity_state (
    entity_type TEXT NOT NULL,
    entity_id   TEXT NOT NULL,
    head_hlc    TEXT NOT NULL,
    PRIMARY KEY (entity_type, entity_id)
);

CREATE TABLE IF NOT EXISTS sync_tombstones (
    entity_type TEXT NOT NULL,
    entity_id   TEXT NOT NULL,
    deleted_hlc TEXT NOT NULL,
    PRIMARY KEY (entity_type, entity_id)
);

CREATE TABLE IF NOT EXISTS sync_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_applied_files (
    device_id  TEXT   NOT NULL,
    file_name  TEXT   NOT NULL,
    sha256     TEXT   NOT NULL,
    applied_at BIGINT NOT NULL,
    PRIMARY KEY (device_id, file_name)
);

-- +goose Down

DROP TABLE IF EXISTS sync_applied_files;
DROP TABLE IF EXISTS sync_meta;
DROP TABLE IF EXISTS sync_tombstones;
DROP TABLE IF EXISTS sync_entity_state;
DROP TABLE IF EXISTS sync_outbox;
