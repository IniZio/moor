-- +goose Up
ALTER TABLE tasks ADD COLUMN self_wake text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN self_ask_end timestamptz;
