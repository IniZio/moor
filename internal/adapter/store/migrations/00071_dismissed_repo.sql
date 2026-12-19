-- +goose Up
ALTER TABLE blocked_requests DROP CONSTRAINT blocked_requests_decision_check;
ALTER TABLE blocked_requests ADD CONSTRAINT blocked_requests_decision_check
    CHECK (decision IN ('', 'allowed', 'allowed_task', 'allowed_repo', 'allowed_task_spec', 'dismissed', 'dismissed_repo'));
CREATE INDEX blocked_requests_dismissed_repo ON blocked_requests (host, port, entry) WHERE decision = 'dismissed_repo';
