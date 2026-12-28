-- +goose Up
ALTER TABLE tasks ADD COLUMN run_until timestamptz;
ALTER TABLE tasks ADD COLUMN commands jsonb NOT NULL DEFAULT '[]';
UPDATE tasks SET run_until = deadline WHERE state IN ('running', 'delivering') AND deadline IS NOT NULL;
