-- +goose Up
ALTER TABLE boxes ADD COLUMN notes jsonb NOT NULL DEFAULT '{}';
