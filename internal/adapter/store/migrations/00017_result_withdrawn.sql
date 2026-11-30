-- +goose Up
ALTER TABLE result_versions
    ADD COLUMN withdrawn_at timestamptz,
    ADD COLUMN withdrawn_by integer,
    ADD COLUMN withdraw_reason text NOT NULL DEFAULT '';
