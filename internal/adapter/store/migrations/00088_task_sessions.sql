-- +goose Up
CREATE TABLE task_sessions (
    task_id  text PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    harness  text NOT NULL,
    run      bigint NOT NULL,
    files    jsonb NOT NULL,
    saved_at timestamptz NOT NULL
);
