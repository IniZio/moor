-- +goose Up
CREATE TABLE boxes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    key text GENERATED ALWAYS AS ('box-' || id) STORED NOT NULL UNIQUE,
    owner text NOT NULL,
    name text NOT NULL,
    machine_id text,
    state text NOT NULL CHECK (state IN ('creating', 'running', 'asleep', 'stopped', 'failed', 'deleted')),
    task_id text,
    sleep_after_seconds bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    changed_at timestamptz NOT NULL,
    UNIQUE (owner, name)
);

CREATE INDEX boxes_machine ON boxes (machine_id);
