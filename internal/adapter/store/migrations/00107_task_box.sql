-- +goose Up
ALTER TABLE tasks ADD COLUMN box_id bigint REFERENCES boxes (id) ON DELETE SET NULL;
