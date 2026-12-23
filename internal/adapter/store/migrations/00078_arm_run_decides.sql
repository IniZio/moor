-- +goose Up
UPDATE tasks SET arm_run = id WHERE event_group LIKE '%+try-%' AND arm_run = '';
ALTER TABLE tasks ADD CONSTRAINT tasks_try_has_arm_run CHECK (event_group NOT LIKE '%+try-%' OR arm_run <> '');
