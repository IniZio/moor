package store

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// EventsAfter lists up to limit event rows of a task whose seq is above after, in seq order. A task with no such
// rows, or no such task, gives none. Rows commit with the task write that made them, in seq order, so a reader that
// asks again from the last seq it saw misses nothing.
func (s *Store) EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error) {
	rows, err := s.db.Query(ctx, "SELECT seq, at, kind, data FROM task_events WHERE task_id = $1 AND seq > $2 ORDER BY seq LIMIT $3", string(id), after, limit)
	if err != nil {
		return nil, fmt.Errorf("events of %s after %d: %w", id, after, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.EventRow, error) {
		r := domain.EventRow{Task: id}
		if err := row.Scan(&r.Seq, &r.At, &r.Kind, &r.Data); err != nil {
			return r, fmt.Errorf("scan: %w", err)
		}
		r.At = r.At.UTC()
		return r, nil
	})
	if err != nil {
		return nil, fmt.Errorf("events of %s after %d: %w", id, after, err)
	}
	return out, nil
}

// TurnRows are up to n of the task's rows below seq before, newest first, that domain.TurnRow says may have begun a
// turn: a person's line and the note that a held line went in. A before of 0 reads from the newest row.
func (s *Store) TurnRows(ctx context.Context, id domain.TaskID, before int64, n int) ([]domain.EventRow, error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	rows, err := s.db.Query(ctx, `SELECT seq, at, kind, data FROM task_events
WHERE task_id = $1 AND seq < $2 AND ((kind = $3 AND data->>'role' = $4) OR (kind = $5 AND starts_with(data->>'text', $6)))
ORDER BY seq DESC LIMIT $7`, string(id), before, string(domain.KindMessage), domain.RolePerson, string(domain.KindNote), domain.PhaseLineOut+": ", n)
	if err != nil {
		return nil, fmt.Errorf("turn rows of %s before %d: %w", id, before, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.EventRow, error) {
		r := domain.EventRow{Task: id}
		if err := row.Scan(&r.Seq, &r.At, &r.Kind, &r.Data); err != nil {
			return r, fmt.Errorf("scan: %w", err)
		}
		r.At = r.At.UTC()
		return r, nil
	})
	if err != nil {
		return nil, fmt.Errorf("turn rows of %s before %d: %w", id, before, err)
	}
	return out, nil
}

// NewestNote is the task's newest note of the phase, and false when it has none.
func (s *Store) NewestNote(ctx context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error) {
	r := domain.EventRow{Task: id}
	err := s.db.QueryRow(ctx, `SELECT seq, at, kind, data FROM task_events
WHERE task_id = $1 AND kind = $2 AND (data->>'text' = $3 OR starts_with(data->>'text', $3 || ': '))
ORDER BY seq DESC LIMIT 1`, string(id), string(domain.KindNote), phase).Scan(&r.Seq, &r.At, &r.Kind, &r.Data)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.EventRow{}, false, nil
	case err != nil:
		return domain.EventRow{}, false, fmt.Errorf("newest %s note of %s: %w", phase, id, err)
	}
	r.At = r.At.UTC()
	return r, true, nil
}

// NewestState is the task's newest state row, and false when it has none.
func (s *Store) NewestState(ctx context.Context, id domain.TaskID) (domain.EventRow, bool, error) {
	r := domain.EventRow{Task: id}
	err := s.db.QueryRow(ctx, "SELECT seq, at, kind, data FROM task_events WHERE task_id = $1 AND kind = $2 ORDER BY seq DESC LIMIT 1",
		string(id), string(domain.KindState)).Scan(&r.Seq, &r.At, &r.Kind, &r.Data)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.EventRow{}, false, nil
	case err != nil:
		return domain.EventRow{}, false, fmt.Errorf("newest state row of %s: %w", id, err)
	}
	r.At = r.At.UTC()
	return r, true, nil
}

// TaskStamp names the state of the tasks the sight sees. It differs after any of them is created or written, because a
// task's version only goes up and no task is deleted, so the count and the sum of versions only grow.
func (s *Store) TaskStamp(ctx context.Context, sight domain.Sight) (string, error) {
	var stamp string
	err := s.db.QueryRow(ctx, "SELECT count(*)::text || '.' || COALESCE(sum(version), 0)::text FROM tasks "+
		"WHERE $1::text[] IS NULL OR repo_host || '/' || repo_path = ANY($1)", sightKeys(sight)).Scan(&stamp)
	if err != nil {
		return "", fmt.Errorf("task stamp: %w", err)
	}
	return stamp, nil
}
