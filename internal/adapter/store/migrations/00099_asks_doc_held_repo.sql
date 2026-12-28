-- +goose Up
ALTER TABLE asks ADD COLUMN doc_held_repo text;
