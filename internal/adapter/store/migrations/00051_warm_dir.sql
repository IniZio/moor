-- +goose Up
ALTER TABLE warm_states
    ADD COLUMN dir text NOT NULL DEFAULT '';
