-- +goose Up
ALTER TABLE asks ADD COLUMN answer_line text;
