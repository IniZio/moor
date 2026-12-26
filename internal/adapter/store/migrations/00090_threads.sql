-- +goose Up
-- A delivery kept before it is read: its body as it came, which only its adapter reads, and how many passes failed it.
ALTER TABLE inbound_events
    ADD COLUMN body jsonb,
    ADD COLUMN tries integer NOT NULL DEFAULT 0;

CREATE INDEX inbound_events_unread ON inbound_events (source, received_at, delivery_id) WHERE outcome = 'stored: not read yet';

CREATE TABLE threads (
    surface text NOT NULL,
    ref text NOT NULL,
    task_id text REFERENCES tasks (id) ON DELETE CASCADE,
    started_by text NOT NULL,
    line jsonb NOT NULL,
    status_ref text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (surface, ref)
);

CREATE TABLE surface_links (
    surface text PRIMARY KEY,
    reason text NOT NULL,
    updated_at timestamptz NOT NULL
);
