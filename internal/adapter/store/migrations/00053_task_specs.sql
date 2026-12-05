-- +goose Up
CREATE TABLE task_specs (
    file text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    text text NOT NULL,
    sha text NOT NULL,
    note text NOT NULL DEFAULT '',
    saved_by text NOT NULL,
    saved_at timestamptz NOT NULL,
    PRIMARY KEY (file, version)
);
