-- +goose Up
CREATE TABLE task_usage (
    task_id text PRIMARY KEY REFERENCES tasks (id) ON DELETE CASCADE,
    steps integer NOT NULL,
    tokens bigint NOT NULL,
    model text NOT NULL DEFAULT '',
    at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE tries (
    id bigserial PRIMARY KEY,
    spec text NOT NULL,
    home_ref text NOT NULL,
    base_ref text NOT NULL DEFAULT '',
    runs integer NOT NULL,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE try_tasks (
    try_id bigint NOT NULL REFERENCES tries (id) ON DELETE CASCADE,
    seq integer NOT NULL,
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    arm text NOT NULL CHECK (arm IN ('cand', 'base')),
    case_input text NOT NULL,
    PRIMARY KEY (try_id, seq)
);
