-- +goose Up
CREATE TABLE task_spec_pauses (
    file text PRIMARY KEY,
    paused_by text NOT NULL,
    paused_at timestamptz NOT NULL
);
