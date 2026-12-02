-- +goose Up
CREATE TABLE fact_lint_bases (
    repo text PRIMARY KEY,
    commit text NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);
