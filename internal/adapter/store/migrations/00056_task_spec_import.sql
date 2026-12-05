-- +goose Up
CREATE TABLE task_spec_import (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    source text NOT NULL,
    skipped jsonb NOT NULL DEFAULT '[]',
    at timestamptz NOT NULL DEFAULT now()
);
