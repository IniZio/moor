-- +goose Up
ALTER TABLE tasks ADD COLUMN in_thread boolean NOT NULL DEFAULT false;
