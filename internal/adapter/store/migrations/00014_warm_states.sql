-- +goose Up
CREATE TABLE warm_states (
    repo_host text NOT NULL,
    repo_path text NOT NULL,
    machine_id text NOT NULL,
    input_hash text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued', 'building', 'ready', 'failed')),
    branch text NOT NULL DEFAULT '',
    commit text NOT NULL DEFAULT '',
    home_commit text NOT NULL DEFAULT '',
    image text NOT NULL DEFAULT '',
    volume text NOT NULL DEFAULT '',
    failure text NOT NULL DEFAULT '',
    queued_at timestamptz NOT NULL,
    built_at timestamptz,
    used_at timestamptz NOT NULL,
    PRIMARY KEY (repo_host, repo_path, machine_id, input_hash)
);

CREATE INDEX warm_states_machine ON warm_states (machine_id, state, queued_at);
