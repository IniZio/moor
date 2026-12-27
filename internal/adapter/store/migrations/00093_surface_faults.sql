-- +goose Up
CREATE TABLE surface_faults (
    surface text NOT NULL,
    scopes text NOT NULL,
    reason text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (surface, scopes)
);
