-- +goose Up
INSERT INTO shadow_copies (arm_run, repo_host, repo_path, version, made, bundle, saved_at)
SELECT t.arm_run, lower(t.repo_host), lower(t.repo_path), 1, m.made, m.bundle, m.saved_at
FROM shadow_made m JOIN tasks t ON t.id = m.task_id
WHERE t.arm_run <> ''
ON CONFLICT (arm_run, repo_host, repo_path) DO NOTHING;
