-- +goose Up
ALTER TABLE warm_states
    ADD COLUMN output text NOT NULL DEFAULT '',
    ADD COLUMN image_bytes bigint NOT NULL DEFAULT 0,
    ADD COLUMN started_at timestamptz,
    ADD COLUMN ended_at timestamptz;
