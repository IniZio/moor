-- +goose Up
ALTER TABLE result_versions ADD COLUMN output text NOT NULL DEFAULT 'result';
