-- +goose Up

CREATE TABLE IF NOT EXISTS note_links (
    source_note_id TEXT   NOT NULL,
    target_note_id TEXT   NOT NULL,
    heading        TEXT   NOT NULL DEFAULT '',
    context        TEXT   NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    PRIMARY KEY (source_note_id, target_note_id, heading)
);
CREATE INDEX IF NOT EXISTS idx_note_links_target ON note_links(target_note_id);

-- +goose Down

DROP INDEX IF EXISTS idx_note_links_target;
DROP TABLE IF EXISTS note_links;
