-- +goose Up

CREATE TABLE comment_threads (
    id          TEXT    PRIMARY KEY,
    note_id     TEXT    NOT NULL,
    scope       TEXT    NOT NULL DEFAULT 'inline',
    block_id    TEXT    NOT NULL DEFAULT '',
    quote_text  TEXT    NOT NULL DEFAULT '',
    resolved_at INTEGER,
    resolved_by TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    deleted_at  INTEGER
);
CREATE INDEX idx_comment_threads_note ON comment_threads(note_id, deleted_at, created_at ASC);

CREATE TABLE comment_messages (
    id         TEXT    PRIMARY KEY,
    thread_id  TEXT    NOT NULL REFERENCES comment_threads(id) ON DELETE CASCADE,
    author     TEXT    NOT NULL DEFAULT 'You',
    body       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    deleted_at INTEGER
);
CREATE INDEX idx_comment_messages_thread ON comment_messages(thread_id, deleted_at, created_at ASC);

-- +goose Down

DROP TABLE IF EXISTS comment_messages;
DROP TABLE IF EXISTS comment_threads;
