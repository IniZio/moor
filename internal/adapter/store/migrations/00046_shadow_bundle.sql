-- +goose Up
ALTER TABLE shadow_made ADD COLUMN bundle bytea;
