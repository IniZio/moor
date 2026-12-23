-- +goose Up
ALTER TABLE tasks ADD COLUMN boxes integer NOT NULL DEFAULT 0;
