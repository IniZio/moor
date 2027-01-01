-- +goose Up
CREATE TABLE named_tasks (
    session_id text        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number     integer     NOT NULL CHECK (number > 0),
    title      text        NOT NULL,
    ask        text        NOT NULL DEFAULT '',
    named_at   timestamptz NOT NULL,
    done_at    timestamptz,
    result     text,
    output     text,
    PRIMARY KEY (session_id, number),
    CHECK ((done_at IS NULL) = (result IS NULL))
);
