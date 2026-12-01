-- +goose Up
ALTER TABLE tasks ADD COLUMN draft_of text NOT NULL DEFAULT '';
