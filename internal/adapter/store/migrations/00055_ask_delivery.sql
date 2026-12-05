-- +goose Up
ALTER TABLE asks ADD COLUMN delivery text NOT NULL DEFAULT '', ADD COLUMN undelivered text NOT NULL DEFAULT '';
