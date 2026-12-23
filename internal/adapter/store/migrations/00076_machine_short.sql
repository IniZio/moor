-- +goose Up
ALTER TABLE machines
    ADD COLUMN short_phase text NOT NULL DEFAULT '',
    ADD COLUMN short_detail text NOT NULL DEFAULT '';
