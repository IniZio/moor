-- +goose Up
ALTER TABLE boxes ADD COLUMN holds bigint NOT NULL DEFAULT 0;
