-- +goose Up
ALTER TABLE tasks ADD COLUMN model text NOT NULL DEFAULT '';
