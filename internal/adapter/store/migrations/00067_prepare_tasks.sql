-- +goose Up
ALTER TABLE tasks ADD COLUMN prepare jsonb;
ALTER TABLE tasks ADD CONSTRAINT tasks_prepare_check CHECK (prepare IS NULL OR (event_source IS NULL AND ref = ''));
ALTER TABLE warm_states ADD COLUMN task_id text NOT NULL DEFAULT '';
ALTER TABLE warm_states DROP CONSTRAINT warm_states_state_check;
ALTER TABLE warm_states ADD CONSTRAINT warm_states_state_check
    CHECK (state IN ('queued', 'building', 'preparing', 'saving', 'checking', 'ready', 'failed'));
CREATE UNIQUE INDEX warm_states_one_prepare ON warm_states (repo_host, repo_path, machine_id)
    WHERE state IN ('preparing', 'saving', 'checking');
