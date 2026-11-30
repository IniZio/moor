-- +goose Up
ALTER TABLE warm_states
    ADD COLUMN box text NOT NULL DEFAULT '';
