-- +goose Up
ALTER TABLE tries
    ALTER COLUMN home_ref DROP NOT NULL,
    ADD COLUMN spec_text text,
    ADD COLUMN spec_version integer,
    ADD COLUMN base_version integer,
    ADD CONSTRAINT tries_one_change CHECK (
        (home_ref IS NULL) = (base_version IS NOT NULL)
        AND (base_version IS NULL OR (spec_text IS NULL) <> (spec_version IS NULL))
    );
