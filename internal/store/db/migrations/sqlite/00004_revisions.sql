-- +goose Up

CREATE TABLE IF NOT EXISTS note_revisions (
    id           TEXT   PRIMARY KEY,
    note_id      TEXT   NOT NULL,
    title        TEXT   NOT NULL DEFAULT '',
    content_json TEXT   NOT NULL,
    plain_text   TEXT   NOT NULL DEFAULT '',
    reason       TEXT   NOT NULL DEFAULT 'auto',
    created_at   BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_note_revisions_note ON note_revisions(note_id, created_at DESC);

-- +goose Down

DROP INDEX IF EXISTS idx_note_revisions_note;
DROP TABLE IF EXISTS note_revisions;
