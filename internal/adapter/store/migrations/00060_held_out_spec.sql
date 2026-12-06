-- +goose Up
ALTER TABLE held_outs DROP CONSTRAINT held_outs_pkey;
ALTER TABLE held_outs
    ADD COLUMN id bigserial PRIMARY KEY,
    ALTER COLUMN home_to DROP NOT NULL,
    ADD CONSTRAINT held_outs_home_to UNIQUE (home_to),
    ADD COLUMN spec_file text NOT NULL DEFAULT '',
    ADD COLUMN spec_from integer NOT NULL DEFAULT 0,
    ADD COLUMN spec_to integer NOT NULL DEFAULT 0,
    ADD CONSTRAINT held_outs_one_change CHECK ((home_to IS NULL) = (spec_file <> ''));
CREATE UNIQUE INDEX held_outs_spec ON held_outs (spec_file, spec_to) WHERE spec_file <> '';
