-- +goose Up
-- A person's level is stored only when it is not the default, participating.
CREATE TABLE notify_levels (
    person text NOT NULL,
    scope text NOT NULL,
    level text NOT NULL CHECK (level IN ('all', 'ignore')),
    PRIMARY KEY (person, scope)
);
CREATE TABLE task_seen (
    person text NOT NULL,
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person, task_id)
);
CREATE TABLE push_subscriptions (
    endpoint text PRIMARY KEY,
    person text NOT NULL,
    p256dh text NOT NULL,
    auth text NOT NULL
);
CREATE INDEX push_subscriptions_person ON push_subscriptions (person);
CREATE TABLE web_push_key (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    public_key text NOT NULL,
    private_key bytea NOT NULL,
    key_id text NOT NULL
);
ALTER TABLE asks ADD COLUMN notified_at timestamptz;
UPDATE asks SET notified_at = now();
ALTER TABLE tasks ADD COLUMN end_notified_at timestamptz;
UPDATE tasks SET end_notified_at = now();
