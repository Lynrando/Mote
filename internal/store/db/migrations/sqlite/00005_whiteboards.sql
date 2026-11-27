-- +goose Up

CREATE TABLE IF NOT EXISTS whiteboards (
  id TEXT PRIMARY KEY,
  folder_id TEXT NULL,
  title TEXT NOT NULL DEFAULT '',
  scene_json TEXT NOT NULL DEFAULT '{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[]}',
  thumbnail_svg TEXT NOT NULL DEFAULT '',
  pinned INTEGER NOT NULL DEFAULT 0,
  is_embedded INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER NULL
);
CREATE INDEX IF NOT EXISTS idx_whiteboards_folder ON whiteboards(folder_id);
CREATE INDEX IF NOT EXISTS idx_whiteboards_updated ON whiteboards(updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_whiteboards_deleted ON whiteboards(deleted_at);

-- +goose Down

DROP INDEX IF EXISTS idx_whiteboards_deleted;
DROP INDEX IF EXISTS idx_whiteboards_updated;
DROP INDEX IF EXISTS idx_whiteboards_folder;
DROP TABLE IF EXISTS whiteboards;
