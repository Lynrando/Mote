-- +goose Up

CREATE TABLE IF NOT EXISTS templates (
    id              TEXT   PRIMARY KEY,
    name            TEXT   NOT NULL,
    icon            TEXT   NOT NULL DEFAULT '',
    description     TEXT   NOT NULL DEFAULT '',
    scope           TEXT   NOT NULL DEFAULT 'any',
    title_pattern   TEXT   NOT NULL DEFAULT '',
    content_json    TEXT   NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}',
    tags_json       TEXT   NOT NULL DEFAULT '[]',
    properties_json TEXT   NOT NULL DEFAULT '{}',
    sort_order      TEXT   NOT NULL DEFAULT '',
    created_at      BIGINT NOT NULL,
    updated_at      BIGINT NOT NULL,
    deleted_at      BIGINT
);
CREATE INDEX IF NOT EXISTS idx_templates_scope ON templates(deleted_at, scope, sort_order);

-- +goose Down

DROP INDEX IF EXISTS idx_templates_scope;
DROP TABLE IF EXISTS templates;
