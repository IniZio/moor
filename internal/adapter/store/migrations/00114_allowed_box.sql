-- +goose Up
ALTER TABLE blocked_requests DROP CONSTRAINT blocked_requests_decision_check;
ALTER TABLE blocked_requests ADD CONSTRAINT blocked_requests_decision_check
    CHECK (decision IN ('', 'allowed', 'allowed_task', 'allowed_repo', 'allowed_task_spec', 'allowed_box', 'dismissed', 'dismissed_repo'));
