-- +goose Up
ALTER TABLE tasks ADD COLUMN repos jsonb NOT NULL DEFAULT '[]';
UPDATE tasks SET repos = jsonb_build_array(jsonb_build_object('repo', repo_host || '/' || repo_path, 'actions', forge));
ALTER TABLE tasks DROP COLUMN forge;
UPDATE task_locks SET lock = (lock - 'repo' - 'commit') || jsonb_build_object('repos', jsonb_build_array(
    jsonb_strip_nulls(jsonb_build_object('repo', lock->'repo', 'commit', lock->'commit'))));
UPDATE task_locks SET lock = jsonb_set(lock, '{unknown}',
    ((lock->'unknown') - 'commit') || jsonb_build_object('commit ' || (lock->'repos'->0->>'repo'), lock->'unknown'->'commit'))
  WHERE lock->'unknown' ? 'commit';
