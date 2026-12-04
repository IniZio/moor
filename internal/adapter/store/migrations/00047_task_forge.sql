-- +goose Up
ALTER TABLE tasks ADD COLUMN forge jsonb NOT NULL DEFAULT '[]';
UPDATE tasks SET forge = '["push", "pull_request"]' WHERE spec_name IS NOT NULL;
