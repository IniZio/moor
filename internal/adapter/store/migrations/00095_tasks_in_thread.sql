-- +goose Up
ALTER TABLE tasks ADD COLUMN in_thread boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN session_heard bigint NOT NULL DEFAULT 0;
