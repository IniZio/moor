package store

import (
	"context"
	"errors"
	"fmt"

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
	out, err := collectEvents(rows, id)
	if err != nil {
		return nil, fmt.Errorf("events of %s after %d: %w", id, after, err)
	}
	return out, nil
}

func collectEvents(rows pgx.Rows, id domain.TaskID) ([]domain.EventRow, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.EventRow, error) { //nolint:wrapcheck // the callers name the task
		r := domain.EventRow{Task: id}
		if err := row.Scan(&r.Seq, &r.At, &r.Kind, &r.Data); err != nil {
			return r, fmt.Errorf("scan: %w", err)
		}
		r.At = r.At.UTC()
		return r, nil
	})
}

// boxRowKinds keeps the rows domain.BoxStatesOf folds, with $2 the kind of a Box row, $3 of a note and $4 the phase that reopens.
const boxRowKinds = `(kind = $2 OR (kind = $3 AND (data->>'text' = $4 OR starts_with(data->>'text', $4 || ': '))))`

// BoxRows lists the rows that tell where a task's Boxes are, in seq order: its Box rows and the notes that reopen it, which
// domain.BoxStatesOf folds. It reads none of the rest of the task's history, which a status that asks only whether the
// task has a Box has no use for.
func (s *Store) BoxRows(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error) {
	rows, err := s.db.Query(ctx, `SELECT seq, at, kind, data FROM task_events
WHERE task_id = $1 AND `+boxRowKinds+`
ORDER BY seq`, string(id), string(domain.KindBox), string(domain.KindNote), domain.PhaseReopened)
	if err != nil {
		return nil, fmt.Errorf("box rows of %s: %w", id, err)
	}
	out, err := collectEvents(rows, id)
	if err != nil {
		return nil, fmt.Errorf("box rows of %s: %w", id, err)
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

// taskStampOf is the stamp of the tasks in the sight of the text[] $1, nil for every task.
const taskStampOf = "(SELECT count(*)::text || '.' || COALESCE(sum(version), 0)::text FROM tasks " +
	"WHERE $1::text[] IS NULL OR repo_host || '/' || repo_path = ANY($1))"

// TaskStamp names the state of the tasks the sight sees. It differs after any of them is created or written, because a
// task's version only goes up and no task is deleted, so the count and the sum of versions only grow.
func (s *Store) TaskStamp(ctx context.Context, sight domain.Sight) (string, error) {
	var stamp string
	err := s.db.QueryRow(ctx, "SELECT "+taskStampOf, sightKeys(sight)).Scan(&stamp)
	if err != nil {
		return "", fmt.Errorf("task stamp: %w", err)
	}
	return stamp, nil
}
