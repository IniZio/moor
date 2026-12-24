-- +goose Up
ALTER TABLE machines ADD COLUMN room jsonb;
