-- +goose Up
ALTER TABLE tasks ADD COLUMN thread text;
CREATE UNIQUE INDEX tasks_one_per_thread ON tasks (thread) WHERE thread IS NOT NULL;
