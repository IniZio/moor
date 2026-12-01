-- +goose Up
-- The slot wait is now queued, and waiting is a task whose agent waits on a person's answer.
ALTER TABLE tasks DROP CONSTRAINT tasks_state_check;
UPDATE tasks SET state = 'queued' WHERE state = 'waiting';
ALTER TABLE tasks ADD CONSTRAINT tasks_state_check CHECK (state IN
    ('queued', 'starting', 'running', 'waiting', 'delivering', 'done', 'failed', 'unanswered', 'superseded', 'cancelled'));
UPDATE task_events SET data = json_build_object(
        'from', CASE data->>'from' WHEN 'waiting' THEN 'queued' ELSE data->>'from' END,
        'to', CASE data->>'to' WHEN 'waiting' THEN 'queued' ELSE data->>'to' END,
        'reason', data->>'reason')
    WHERE kind = 'state' AND (data->>'from' = 'waiting' OR data->>'to' = 'waiting');
DROP INDEX tasks_waiting;
CREATE INDEX tasks_queued ON tasks (created_at, id) WHERE state = 'queued';
DROP INDEX tasks_on_machine;
CREATE INDEX tasks_on_machine ON tasks (machine_id, created_at) WHERE state IN ('starting', 'running', 'waiting', 'delivering');

CREATE TABLE asks (
    id bigserial PRIMARY KEY,
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    call_key text NOT NULL,
    kind text NOT NULL,
    text text NOT NULL,
    options jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL DEFAULT now(),
    answer text,
    answered_by text NOT NULL DEFAULT '',
    answered_at timestamptz,
    superseded_at timestamptz,
    UNIQUE (task_id, call_key)
);
