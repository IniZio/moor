-- +goose Up
ALTER TABLE result_versions ADD COLUMN summary text NOT NULL DEFAULT '';
