-- +goose Up
ALTER TABLE tries ADD COLUMN sent_digest text;
