-- +goose Up
CREATE INDEX tasks_done_on_machine ON tasks (machine_id, keep_until) WHERE state = 'done';
