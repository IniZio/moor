-- +goose Up
ALTER TABLE threads DROP COLUMN status_ref;
