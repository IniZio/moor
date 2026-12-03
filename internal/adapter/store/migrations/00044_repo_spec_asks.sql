-- +goose Up
ALTER TABLE asks ADD COLUMN repo_spec_base int, ADD COLUMN repo_spec_text text, ADD COLUMN expires_at timestamptz;
