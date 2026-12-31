-- +goose Up
ALTER TABLE boxes ADD COLUMN repo_host text NOT NULL DEFAULT '', ADD COLUMN repo_path text NOT NULL DEFAULT '';
