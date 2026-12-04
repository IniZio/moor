-- +goose Up
ALTER TABLE tasks ADD COLUMN idle_until timestamptz;
