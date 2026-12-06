-- +goose Up
ALTER TABLE tries ADD COLUMN retry_key text;

CREATE UNIQUE INDEX tries_retry_key ON tries (created_by, retry_key) WHERE retry_key IS NOT NULL;
