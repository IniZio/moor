-- +goose Up
CREATE TABLE device_signins (
    user_code text PRIMARY KEY,
    device_hash bytea NOT NULL UNIQUE,
    name text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    decision text NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'refused')),
    decided_by text NOT NULL DEFAULT ''
);
