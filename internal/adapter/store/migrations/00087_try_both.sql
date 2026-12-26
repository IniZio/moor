-- +goose Up
ALTER TABLE tries
    DROP CONSTRAINT tries_one_change,
    ADD CONSTRAINT tries_one_change CHECK (
        (home_ref IS NOT NULL OR base_version IS NOT NULL)
        AND (base_version IS NULL OR (spec_text IS NULL) <> (spec_version IS NULL))
    );
