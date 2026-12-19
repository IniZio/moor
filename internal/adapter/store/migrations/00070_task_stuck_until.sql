-- +goose Up
ALTER TABLE tasks ADD COLUMN stuck_until timestamptz;
