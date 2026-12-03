-- +goose Up
ALTER TABLE secret_values ADD COLUMN repo text NOT NULL DEFAULT '';
ALTER TABLE secret_values DROP CONSTRAINT secret_values_pkey;
ALTER TABLE secret_values ADD PRIMARY KEY (repo, connection);
