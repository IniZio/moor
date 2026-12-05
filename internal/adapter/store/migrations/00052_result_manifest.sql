-- +goose Up
ALTER TABLE result_versions ADD COLUMN manifest jsonb;
