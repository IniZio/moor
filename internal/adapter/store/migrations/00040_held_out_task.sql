-- +goose Up
ALTER TABLE held_outs ADD COLUMN task_id text NOT NULL DEFAULT '', ADD COLUMN pull integer NOT NULL DEFAULT 0;
CREATE INDEX held_outs_task ON held_outs (task_id) WHERE task_id <> '';
