-- +goose Up

CREATE TABLE IF NOT EXISTS workspace_prefs (
    key        TEXT    PRIMARY KEY,
    value_json TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
);

-- +goose Down

DROP TABLE IF EXISTS workspace_prefs;
