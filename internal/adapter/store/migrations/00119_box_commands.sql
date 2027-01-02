-- +goose Up
CREATE TABLE box_commands (
    box_id bigint NOT NULL REFERENCES boxes (id) ON DELETE CASCADE,
    n integer NOT NULL,
    person text NOT NULL,
    client text NOT NULL DEFAULT '',
    task_id text NOT NULL DEFAULT '',
    command text NOT NULL,
    phase text NOT NULL DEFAULT 'running',
    code integer NOT NULL DEFAULT 0,
    started_at timestamptz NOT NULL,
    ended_at timestamptz,
    PRIMARY KEY (box_id, n)
);
