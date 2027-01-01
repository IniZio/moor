package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const namedColumns = "session_id, number, title, ask, named_at, done_at, result, output"

func scanNamed(row pgx.CollectableRow) (domain.NamedTask, error) {
	var n domain.NamedTask
	var done *time.Time
	var result, output *string
	if err := row.Scan(&n.Session, &n.Number, &n.Title, &n.Ask, &n.NamedAt, &done, &result, &output); err != nil {
		return domain.NamedTask{}, fmt.Errorf("scan named task: %w", err)
	}
	n.NamedAt = n.NamedAt.UTC()
	if done != nil {
		n.DoneAt = done.UTC()
	}
	if result != nil {
		n.Result = *result
	}
	if output != nil {
		n.Output = *output
	}
	return n, nil
}

// NameTask renames the session's task of number, domain.ErrNotFound when it has none, and number 0 names a new one with the next number.
func (s *Store) NameTask(ctx context.Context, session domain.TaskID, number int, title, ask string, at time.Time) (domain.NamedTask, error) {
	return s.changeNamed(ctx, session, number, number == 0, func(cur domain.NamedTask) (domain.NamedTask, error) { return cur.Named(title, ask, at) })
}

// FinishNamedTask finishes the session's task of number, domain.ErrNotFound when it has none.
func (s *Store) FinishNamedTask(ctx context.Context, session domain.TaskID, number int, result, output string, at time.Time) (domain.NamedTask, error) {
	return s.changeNamed(ctx, session, number, false, func(cur domain.NamedTask) (domain.NamedTask, error) { return cur.Finished(result, output, at) })
}

// changeNamed applies change to the task in a transaction that holds the session row, so two namings never take one number.
func (s *Store) changeNamed(ctx context.Context, session domain.TaskID, number int, create bool, change func(domain.NamedTask) (domain.NamedTask, error)) (domain.NamedTask, error) {
	var out domain.NamedTask
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockSession(ctx, tx, session); err != nil {
			return err
		}
		number, err := numberFor(ctx, tx, session, number, create)
		if err != nil {
			return err
		}
		cur, err := readNamed(ctx, tx, session, number, create)
		if err != nil {
			return err
		}
		if out, err = change(cur); err != nil {
			return err
		}
		return writeNamed(ctx, tx, out)
	})
	return out, err //nolint:wrapcheck // each step names the task
}

// numberFor is number, or the session's next number when it is 0 and the call names a new task.
func numberFor(ctx context.Context, tx pgx.Tx, session domain.TaskID, number int, create bool) (int, error) {
	if number != 0 || !create {
		return number, nil
	}
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(number), 0) + 1 FROM named_tasks WHERE session_id = $1", string(session)).Scan(&number); err != nil {
		return 0, fmt.Errorf("number the next task of %s: %w", session, err)
	}
	return number, nil
}

func writeNamed(ctx context.Context, tx pgx.Tx, n domain.NamedTask) error {
	_, err := tx.Exec(ctx, "INSERT INTO named_tasks ("+namedColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (session_id, number) DO UPDATE SET title = EXCLUDED.title, ask = EXCLUDED.ask, done_at = EXCLUDED.done_at, result = EXCLUDED.result, output = EXCLUDED.output",
		string(n.Session), n.Number, n.Title, n.Ask, n.NamedAt, nullTime(n.DoneAt), nullText(n.Result), nullText(n.Output))
	if err != nil {
		return fmt.Errorf("write task %d of %s: %w", n.Number, n.Session, err)
	}
	return nil
}

func lockSession(ctx context.Context, tx pgx.Tx, session domain.TaskID) error {
	var one int
	err := tx.QueryRow(ctx, "SELECT 1 FROM tasks WHERE id = $1 FOR NO KEY UPDATE", string(session)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("session %s: %w", session, domain.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("lock session %s: %w", session, err)
	}
	return nil
}

// readNamed reads the task, or a new one of number when create is set and it has no row.
func readNamed(ctx context.Context, tx pgx.Tx, session domain.TaskID, number int, create bool) (domain.NamedTask, error) {
	rows, err := tx.Query(ctx, "SELECT "+namedColumns+" FROM named_tasks WHERE session_id = $1 AND number = $2", string(session), number)
	if err != nil {
		return domain.NamedTask{}, fmt.Errorf("read task %d of %s: %w", number, session, err)
	}
	cur, err := pgx.CollectExactlyOneRow(rows, scanNamed)
	switch {
	case errors.Is(err, pgx.ErrNoRows) && create:
		return domain.NamedTask{Session: session, Number: number}, nil
	case errors.Is(err, pgx.ErrNoRows):
		return domain.NamedTask{}, fmt.Errorf("task %d of %s: %w", number, session, domain.ErrNotFound)
	case err != nil:
		return domain.NamedTask{}, fmt.Errorf("read task %d of %s: %w", number, session, err)
	}
	return cur, nil
}

// NamedTasks lists the session's tasks in number order.
func (s *Store) NamedTasks(ctx context.Context, session domain.TaskID) ([]domain.NamedTask, error) {
	rows, err := s.db.Query(ctx, "SELECT "+namedColumns+" FROM named_tasks WHERE session_id = $1 ORDER BY number", string(session))
	if err != nil {
		return nil, fmt.Errorf("named tasks of %s: %w", session, err)
	}
	out, err := pgx.CollectRows(rows, scanNamed)
	if err != nil {
		return nil, fmt.Errorf("named tasks of %s: %w", session, err)
	}
	return out, nil
}
