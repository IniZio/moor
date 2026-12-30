-- +goose Up
CREATE UNIQUE INDEX boxes_owner_name_held ON boxes (owner, name) WHERE state <> 'deleted';
ALTER TABLE boxes DROP CONSTRAINT boxes_owner_name_key;
