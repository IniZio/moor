-- +goose Up
ALTER TABLE asks ALTER COLUMN task_id DROP NOT NULL;
ALTER TABLE asks ADD COLUMN proposed_by text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX asks_without_task_key ON asks (call_key) WHERE task_id IS NULL;
