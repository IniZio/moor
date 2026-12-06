-- +goose Up
ALTER TABLE blocked_requests
    ADD COLUMN resource text NOT NULL DEFAULT '',
    ADD COLUMN grant_name text NOT NULL DEFAULT '';
UPDATE blocked_requests SET resource = 'host', grant_name = host WHERE reason IN ('host_not_allowed', 'request_not_allowed', 'needs_approval');
UPDATE blocked_requests SET resource = 'forge', grant_name = CASE WHEN reason = 'forge_not_granted' THEN 'read' ELSE '' END
    WHERE reason NOT IN ('host_not_allowed', 'request_not_allowed', 'needs_approval');
