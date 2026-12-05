-- +goose Up
ALTER TABLE asks ADD COLUMN task_spec_file text, ADD COLUMN task_spec_base int, ADD COLUMN task_spec_text text;
