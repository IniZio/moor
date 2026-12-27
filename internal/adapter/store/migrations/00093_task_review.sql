-- +goose Up
ALTER TABLE tasks ADD COLUMN review text NOT NULL DEFAULT '';
UPDATE tasks t SET review = CASE
    WHEN EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = t.id AND e.kind = 'note' AND e.data->>'text' = 'review started') THEN 'taken'
    WHEN EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = t.id AND e.kind = 'note' AND e.data->>'text' = 'review sent') THEN 'typed'
    ELSE 'owed'
END
WHERE t.state IN ('running', 'waiting') AND t.review_prompt <> ''
    AND (SELECT count(*) FROM result_versions v JOIN result_versions f ON f.task_id = v.task_id AND f.version = 1
         WHERE v.task_id = t.id AND v.output = f.output) = 1;
