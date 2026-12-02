-- +goose Up
ALTER TABLE asks ADD COLUMN branch text NOT NULL DEFAULT '', ADD COLUMN change text NOT NULL DEFAULT '';
