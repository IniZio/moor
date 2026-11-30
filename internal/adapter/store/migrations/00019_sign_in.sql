-- +goose Up
CREATE TABLE people (
    forge_host text NOT NULL,
    forge_user_id text NOT NULL,
    login text NOT NULL,
    name text NOT NULL,
    tokens bytea,
    key_id text,
    access_ends timestamptz,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (forge_host, forge_user_id),
    CHECK ((tokens IS NULL) = (key_id IS NULL))
);

CREATE TABLE sign_in_sessions (
    id bytea PRIMARY KEY,
    forge_host text NOT NULL,
    forge_user_id text NOT NULL,
    started_at timestamptz NOT NULL,
    used_at timestamptz NOT NULL,
    FOREIGN KEY (forge_host, forge_user_id) REFERENCES people ON DELETE CASCADE
);

CREATE INDEX sign_in_sessions_person ON sign_in_sessions (forge_host, forge_user_id);

CREATE TABLE sign_in_states (
    state bytea PRIMARY KEY,
    verifier text NOT NULL,
    return_to text NOT NULL,
    created_at timestamptz NOT NULL
);
