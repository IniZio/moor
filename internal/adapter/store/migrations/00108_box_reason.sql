-- +goose Up
ALTER TABLE boxes ADD COLUMN reason text NOT NULL DEFAULT '';
