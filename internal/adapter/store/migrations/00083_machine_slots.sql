-- +goose Up
ALTER TABLE machines ADD COLUMN slots integer NOT NULL DEFAULT 0;
