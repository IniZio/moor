-- +goose Up
ALTER TABLE boxes ADD COLUMN used_at timestamptz;
