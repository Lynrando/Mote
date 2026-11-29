-- +goose Up

ALTER TABLE templates ADD COLUMN database_id TEXT;
ALTER TABLE templates ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_templates_database ON templates(database_id, deleted_at, sort_order);

-- +goose Down

DROP INDEX IF EXISTS idx_templates_database;
