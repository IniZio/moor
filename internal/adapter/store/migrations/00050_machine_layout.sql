-- +goose Up
ALTER TABLE machines
    ADD COLUMN layout text NOT NULL DEFAULT '';
