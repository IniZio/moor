-- +goose Up
ALTER TABLE device_signins ADD COLUMN purpose text NOT NULL DEFAULT '' CHECK (purpose IN ('', 'host'));
