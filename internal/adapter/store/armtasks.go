package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// TasksOfArm lists every task whose arm run is armRun, oldest first in the order of Task.MadeBefore. A task of no arm
// is never listed, so an empty armRun gives none.
func (s *Store) TasksOfArm(ctx context.Context, armRun domain.TaskID) ([]domain.Task, error) {
	if armRun == "" {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, selectTask+"WHERE arm_run = $1 ORDER BY created_at, length(id), id", string(armRun))
	if err != nil {
		return nil, fmt.Errorf("tasks of arm %s: %w", armRun, err)
	}
	defer rows.Close()
	var out []domain.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks of arm %s: %w", armRun, err)
	}
	return out, nil
}

// StateRows lists the state rows of each task of ids, in seq order, and no other row. EventsAfter reads a page of rows
// of every kind, so a long task's state rows can lie past the page it reads; a task has few state rows, and this reads
// them all.
func (s *Store) StateRows(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID][]domain.EventRow, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = string(id)
	}
	rows, err := s.db.Query(ctx, "SELECT task_id, seq, at, kind, data FROM task_events WHERE task_id = ANY($1) AND kind = $2 ORDER BY task_id, seq",
		keys, string(domain.KindState))
	if err != nil {
		return nil, fmt.Errorf("state rows of %d tasks: %w", len(ids), err)
	}
	out := map[domain.TaskID][]domain.EventRow{}
	var r domain.EventRow
	var id string
	_, err = pgx.ForEachRow(rows, []any{&id, &r.Seq, &r.At, &r.Kind, &r.Data}, func() error {
		r.Task, r.At = domain.TaskID(id), r.At.UTC()
		out[r.Task] = append(out[r.Task], r)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("state rows of %d tasks: %w", len(ids), err)
	}
	return out, nil
}
