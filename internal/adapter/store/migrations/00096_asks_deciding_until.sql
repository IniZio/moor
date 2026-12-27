-- +goose Up
ALTER TABLE asks ADD COLUMN deciding_until timestamptz;
