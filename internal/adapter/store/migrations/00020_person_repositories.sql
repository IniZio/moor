-- +goose Up
CREATE TABLE person_repositories (
    forge_host text NOT NULL,
    forge_user_id text NOT NULL,
    repositories jsonb NOT NULL,
    fetched_at timestamptz NOT NULL,
    failed_at timestamptz,
    outdated boolean NOT NULL DEFAULT false,
    PRIMARY KEY (forge_host, forge_user_id),
    FOREIGN KEY (forge_host, forge_user_id) REFERENCES people ON DELETE CASCADE
);
