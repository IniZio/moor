-- +goose Up
ALTER TABLE machines ADD COLUMN update_state text NOT NULL DEFAULT '',
	ADD COLUMN update_build text NOT NULL DEFAULT '',
	ADD COLUMN update_since timestamptz;
