-- +goose Up
CREATE TABLE home_heads (
    repo text PRIMARY KEY,
    commit text NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE held_outs (
    home_to text PRIMARY KEY,
    home_from text NOT NULL,
    tries bigint[] NOT NULL,
    verdict text NOT NULL DEFAULT '',
    change text NOT NULL DEFAULT '',
    at timestamptz NOT NULL DEFAULT now()
);
