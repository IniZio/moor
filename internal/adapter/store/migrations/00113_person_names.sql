-- +goose Up
CREATE TABLE person_names (
    person text PRIMARY KEY,
    name text NOT NULL
);
