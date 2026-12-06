-- +goose Up
ALTER TABLE asks ADD COLUMN doc text, ADD COLUMN doc_base int, ADD COLUMN doc_text text;
UPDATE asks SET doc = task_spec_file, doc_base = task_spec_base, doc_text = task_spec_text
    WHERE task_spec_file IS NOT NULL AND task_spec_base IS NOT NULL AND task_spec_text IS NOT NULL;
UPDATE asks SET doc = 'repo_spec', doc_base = repo_spec_base, doc_text = repo_spec_text
    WHERE doc IS NULL AND repo_spec_base IS NOT NULL AND repo_spec_text IS NOT NULL;
