-- +goose Up
ALTER TABLE machines ADD COLUMN can jsonb;
