-- +goose Up

ALTER TABLE databases ADD COLUMN folder_id TEXT;
ALTER TABLE databases ADD COLUMN system_props_json TEXT NOT NULL DEFAULT '{"content":true,"edited":true,"created":false}';
CREATE INDEX IF NOT EXISTS idx_databases_folder ON databases(folder_id, deleted_at, sort_order);

-- +goose Down

DROP INDEX IF EXISTS idx_databases_folder;
