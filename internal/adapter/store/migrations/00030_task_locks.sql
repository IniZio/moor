-- +goose Up
CREATE TABLE task_locks (
    task_id text PRIMARY KEY REFERENCES tasks (id),
    lock jsonb NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);
