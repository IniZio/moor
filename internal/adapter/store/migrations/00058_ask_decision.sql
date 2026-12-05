-- +goose Up
ALTER TABLE asks ADD COLUMN decision text NOT NULL DEFAULT '';
