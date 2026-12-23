-- +goose Up
CREATE TABLE shadow_copies (
    arm_run   text        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    repo_host text        NOT NULL,
    repo_path text        NOT NULL,
    version   bigint      NOT NULL CHECK (version > 0),
    seeded    jsonb,
    made      jsonb       NOT NULL,
    bundle    bytea,
    saved_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (arm_run, repo_host, repo_path)
);
