-- +goose Up
ALTER TABLE tasks ADD COLUMN spec_version integer NOT NULL DEFAULT 0;
