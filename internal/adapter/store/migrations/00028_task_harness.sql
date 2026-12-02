-- +goose Up
ALTER TABLE tasks ADD COLUMN harness text NOT NULL DEFAULT '';
