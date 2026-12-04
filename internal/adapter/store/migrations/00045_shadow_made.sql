-- +goose Up
CREATE TABLE shadow_made (
    task_id text PRIMARY KEY REFERENCES tasks (id) ON DELETE CASCADE,
    made jsonb NOT NULL,
    saved_at timestamptz NOT NULL DEFAULT now()
);
