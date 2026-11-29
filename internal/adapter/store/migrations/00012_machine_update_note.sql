-- +goose Up
ALTER TABLE machines ADD COLUMN update_note text NOT NULL DEFAULT '';
