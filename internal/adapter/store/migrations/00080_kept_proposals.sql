-- +goose Up
CREATE TABLE kept_proposals (
    id         bigserial   PRIMARY KEY,
    task_id    text        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    key        text        NOT NULL,
    text       text        NOT NULL,
    files      jsonb,
    spec       jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (task_id, key)
);

-- +goose Down
DROP TABLE kept_proposals;
