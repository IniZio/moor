-- +goose Up
ALTER TABLE tasks ADD COLUMN run_until timestamptz;
ALTER TABLE tasks ADD COLUMN commands jsonb NOT NULL DEFAULT '[]';
