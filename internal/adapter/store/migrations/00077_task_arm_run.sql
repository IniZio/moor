-- +goose Up
ALTER TABLE tasks ADD COLUMN arm_run text NOT NULL DEFAULT '';
UPDATE tasks SET arm_run = id WHERE event_group LIKE '%+try-%';
CREATE INDEX tasks_arm_run ON tasks (arm_run) WHERE arm_run <> '';
