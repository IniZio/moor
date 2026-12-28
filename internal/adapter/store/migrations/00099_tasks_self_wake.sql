-- +goose Up
ALTER TABLE tasks ADD COLUMN self_wake text NOT NULL DEFAULT '';
