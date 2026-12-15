-- +goose Up

ALTER TABLE notes ADD COLUMN inbox_state TEXT NOT NULL DEFAULT '';
ALTER TABLE notes ADD COLUMN inbox_entered_at INTEGER;
ALTER TABLE notes ADD COLUMN inbox_stage_changed_at INTEGER;

CREATE INDEX IF NOT EXISTS idx_notes_inbox_lifecycle
    ON notes(folder_id, inbox_state, deleted_at);

-- +goose Down

DROP INDEX IF EXISTS idx_notes_inbox_lifecycle;
