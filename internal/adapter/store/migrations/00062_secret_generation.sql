-- +goose Up
CREATE TABLE secret_generation (n bigint NOT NULL);
INSERT INTO secret_generation (n) VALUES (0);
