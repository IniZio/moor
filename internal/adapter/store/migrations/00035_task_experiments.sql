-- +goose Up
ALTER TABLE tasks ADD COLUMN experiments jsonb NOT NULL DEFAULT '{}';
