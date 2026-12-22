-- +goose Up
ALTER TABLE tasks ADD COLUMN awaits text NOT NULL DEFAULT '';
