-- +goose Up
CREATE TABLE person_accounts (
    surface text NOT NULL,
    account_id text NOT NULL,
    person text NOT NULL,
    login text NOT NULL,
    linked_at timestamptz NOT NULL,
    PRIMARY KEY (surface, account_id)
);
CREATE INDEX person_accounts_person ON person_accounts (person, linked_at DESC);
