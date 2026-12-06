-- +goose Up
ALTER TABLE secret_values ADD COLUMN set_by text NOT NULL DEFAULT '';
