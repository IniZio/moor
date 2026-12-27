-- +goose Up
ALTER TABLE tasks ADD COLUMN person_waits boolean NOT NULL DEFAULT true;
