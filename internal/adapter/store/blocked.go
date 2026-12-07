package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// RecordBlocked inserts the row or counts one more on the row of the same task, proxy, host, port, method, path
// and detail. A decision already made stays.
func (s *Store) RecordBlocked(ctx context.Context, h domain.BlockedHit) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO blocked_requests (task_id, proxy, host, port, method, path, rule, entry, reason, detail, resource, grant_name, first_at, last_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
		ON CONFLICT (task_id, proxy, host, port, method, path, detail)
		DO UPDATE SET count = blocked_requests.count + 1, last_at = EXCLUDED.last_at, reason = EXCLUDED.reason,
			rule = EXCLUDED.rule, entry = EXCLUDED.entry, resource = EXCLUDED.resource, grant_name = EXCLUDED.grant_name`,
		string(h.Task), string(h.Proxy), h.Host, h.Port, string(h.Method), h.Path, h.Rule, h.Entry, string(h.Reason), h.Detail, string(h.Resource), h.Grant, h.At.UTC())
	if err != nil {
		return fmt.Errorf("record blocked request: %w", err)
	}
	return nil
}

const selectBlocked = "SELECT id, task_id, proxy, host, port, method, path, rule, entry, reason, detail, resource, grant_name, count, first_at, last_at, decision, decided_by, decided_at FROM blocked_requests "

func scanBlocked(row pgx.Row) (domain.BlockedRequest, error) {
	var b domain.BlockedRequest
	var decided *time.Time
	err := row.Scan(&b.ID, &b.Task, &b.Proxy, &b.Host, &b.Port, &b.Method, &b.Path, &b.Rule, &b.Entry, &b.Reason, &b.Detail, &b.Resource, &b.Grant, &b.Count, &b.FirstAt, &b.LastAt, &b.Decision, &b.DecidedBy, &decided)
	if err != nil {
		return domain.BlockedRequest{}, fmt.Errorf("read blocked request: %w", err)
	}
	b.FirstAt, b.LastAt = b.FirstAt.UTC(), b.LastAt.UTC()
	if decided != nil {
		b.DecidedAt = decided.UTC()
	}
	return b, nil
}

func (s *Store) BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error) {
	rows, err := s.pool.Query(ctx, selectBlocked+"WHERE task_id = $1 ORDER BY id", string(task))
	if err != nil {
		return nil, fmt.Errorf("blocked requests of %s: %w", task, err)
	}
	defer rows.Close()
	var out []domain.BlockedRequest
	for rows.Next() {
		b, err := scanBlocked(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("blocked requests of %s: %w", task, err)
	}
	return out, nil
}

func (s *Store) BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error) {
	b, err := scanBlocked(s.pool.QueryRow(ctx, selectBlocked+"WHERE id = $1", int64(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BlockedRequest{}, fmt.Errorf("blocked request %d: %w", id, domain.ErrNotFound)
	}
	return b, err
}

// DecideBlocked decides every row of ids in one statement, domain.ErrNotFound when one of them is not there.
func (s *Store) DecideBlocked(ctx context.Context, ids []domain.BlockedID, d domain.Decision, by string, at time.Time) error {
	keys := make([]int64, len(ids))
	for i, id := range ids {
		keys[i] = int64(id)
	}
	tag, err := s.pool.Exec(ctx, "UPDATE blocked_requests SET decision = $2, decided_by = $3, decided_at = $4 WHERE id = ANY($1)",
		keys, string(d), by, at.UTC())
	switch {
	case err != nil:
		return fmt.Errorf("decide blocked requests %v: %w", ids, err)
	case tag.RowsAffected() < int64(len(slices.Compact(slices.Sorted(slices.Values(keys))))):
		return fmt.Errorf("blocked requests %v: %w", ids, domain.ErrNotFound)
	}
	return nil
}

// SettleBlocked decides every row in scope in one statement, in whichever task it waits, and counts them.
func (s *Store) SettleBlocked(ctx context.Context, in domain.BlockedScope, d domain.Decision, by string, at time.Time) (int, error) {
	hosts, ports, entries := make([]string, len(in.Lines)), make([]int32, len(in.Lines)), make([]string, len(in.Lines))
	for i, l := range in.Lines {
		hosts[i], ports[i], entries[i] = l.Host, int32(l.Port), l.Entry //nolint:gosec // a port fits in 16 bits
	}
	tag, err := s.pool.Exec(ctx, `UPDATE blocked_requests b SET decision = $1, decided_by = $2, decided_at = $3 FROM tasks t
		WHERE t.id = b.task_id AND b.decision = '' AND b.proxy = $4
		AND (b.host, b.port, b.entry) IN (SELECT * FROM unnest($5::text[], $6::int[], $7::text[]))
		AND b.reason = ANY($8) AND CASE WHEN $9 <> '' THEN t.spec_file = $9 ELSE t.repo_host = $10 AND t.repo_path = $11 END`,
		string(d), by, at.UTC(), string(domain.BoxProxy), hosts, ports, entries,
		[]string{string(domain.DenyHost), string(domain.DenyRequest)}, in.File, string(in.Repo.Host), string(in.Repo.Path))
	if err != nil {
		return 0, fmt.Errorf("settle blocked requests %v: %w", in.Lines, err)
	}
	return int(tag.RowsAffected()), nil
}
