-- +goose Up
CREATE TABLE service_tokens (
    name text PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL
);
