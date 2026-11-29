-- +goose Up
ALTER TABLE machines
    ADD COLUMN box_image text NOT NULL DEFAULT '',
    ADD COLUMN box_content text NOT NULL DEFAULT '';
