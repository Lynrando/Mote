-- +goose Up

ALTER TABLE folders ADD COLUMN hidden_at INTEGER;
ALTER TABLE databases ADD COLUMN hidden_at INTEGER;
ALTER TABLE notes ADD COLUMN hidden_at INTEGER;
ALTER TABLE whiteboards ADD COLUMN hidden_at INTEGER;

CREATE INDEX IF NOT EXISTS idx_folders_hidden ON folders(hidden_at);
CREATE INDEX IF NOT EXISTS idx_databases_hidden ON databases(hidden_at);
CREATE INDEX IF NOT EXISTS idx_notes_hidden ON notes(hidden_at);
CREATE INDEX IF NOT EXISTS idx_whiteboards_hidden ON whiteboards(hidden_at);

-- +goose Down

DROP INDEX IF EXISTS idx_whiteboards_hidden;
DROP INDEX IF EXISTS idx_notes_hidden;
DROP INDEX IF EXISTS idx_databases_hidden;
DROP INDEX IF EXISTS idx_folders_hidden;
