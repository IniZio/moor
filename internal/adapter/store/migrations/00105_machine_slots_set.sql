-- +goose Up
ALTER TABLE machines ADD COLUMN slots_set integer;
