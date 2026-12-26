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

INSERT INTO person_accounts (surface, account_id, person, login, linked_at)
SELECT 'github', p.forge_user_id, p.forge_host || '/' || p.forge_user_id, p.login, p.updated_at
FROM people p
WHERE NOT EXISTS (SELECT 1 FROM people o WHERE o.forge_user_id = p.forge_user_id AND o.forge_host <> p.forge_host);
