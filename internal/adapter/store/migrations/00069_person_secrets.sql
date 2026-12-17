-- +goose Up
CREATE TABLE person_secrets (
    person text NOT NULL,
    connection text NOT NULL,
    value bytea NOT NULL,
    key_id text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (person, connection)
);
