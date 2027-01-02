-- +goose Up
ALTER TABLE tasks ADD COLUMN host text NOT NULL DEFAULT '';

CREATE TABLE default_host (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    machine_id text NOT NULL REFERENCES machines (id) ON DELETE CASCADE
);
