-- +goose Up
ALTER TABLE asks ADD COLUMN doc_repo text;
