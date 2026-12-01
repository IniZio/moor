-- +goose Up
CREATE TABLE git_mirrors (
    machine_id text NOT NULL,
    repo_host text NOT NULL,
    repo_path text NOT NULL,
    branch text NOT NULL DEFAULT '',
    tip text NOT NULL DEFAULT '',
    size_bytes bigint NOT NULL DEFAULT 0,
    packs integer NOT NULL DEFAULT 0,
    filled_at timestamptz,
    refreshed_at timestamptz,
    used_at timestamptz,
    first_fill_seconds double precision NOT NULL DEFAULT 0,
    failure text NOT NULL DEFAULT '',
    PRIMARY KEY (machine_id, repo_host, repo_path)
);
