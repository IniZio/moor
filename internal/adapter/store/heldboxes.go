package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectBoxes = `SELECT id, key, owner, name, machine_id, state, reason, task_id, sleep_after_seconds, used_at, holds, created_at, changed_at, repo_host, repo_path, notes FROM boxes `

func scanBox(row pgx.CollectableRow) (domain.Box, error) {
	var b domain.Box
	var host, task *string
	var sleep int64
	var used *time.Time
	if err := row.Scan(&b.ID, &b.Key, &b.Owner, &b.Name, &host, &b.State, &b.Reason, &task, &sleep, &used, &b.Holds, &b.CreatedAt, &b.ChangedAt, &b.Repo.Host, &b.Repo.Path, &b.Notes); err != nil {
		return domain.Box{}, fmt.Errorf("scan box: %w", err)
	}
	if host != nil {
		b.Host = domain.RunnerID(*host)
	}
	if task != nil {
		b.Task = domain.TaskID(*task)
	}
	b.SleepAfter = time.Duration(sleep) * time.Second
	if used != nil {
		b.UsedAt = used.UTC()
	}
	b.CreatedAt, b.ChangedAt = b.CreatedAt.UTC(), b.ChangedAt.UTC()
	if len(b.Notes) == 0 {
		b.Notes = nil
	}
	return b, nil
}

func (s *Store) boxRows(ctx context.Context, where string, args ...any) ([]domain.Box, error) {
	rows, err := s.db.Query(ctx, selectBoxes+where, args...)
	if err != nil {
		return nil, fmt.Errorf("boxes: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanBox)
	if err != nil {
		return nil, fmt.Errorf("boxes: %w", err)
	}
	return out, nil
}

func (s *Store) oneBox(ctx context.Context, where string, args ...any) (domain.Box, error) {
	rows, err := s.db.Query(ctx, selectBoxes+where, args...)
	if err != nil {
		return domain.Box{}, fmt.Errorf("box: %w", err)
	}
	b, err := pgx.CollectExactlyOneRow(rows, scanBox)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Box{}, fmt.Errorf("box: %w", domain.ErrNotFound)
	}
	if err != nil {
		return domain.Box{}, fmt.Errorf("box: %w", err)
	}
	return b, nil
}

func nullText[T ~string](v T) *string {
	if v == "" {
		return nil
	}
	s := string(v)
	return &s
}

func (s *Store) MakeBox(ctx context.Context, b domain.Box) (domain.Box, error) {
	rows, err := s.db.Query(ctx, `INSERT INTO boxes (owner, name, machine_id, state, task_id, sleep_after_seconds, created_at, changed_at, repo_host, repo_path)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id, key, owner, name, machine_id, state, reason, task_id, sleep_after_seconds, used_at, holds, created_at, changed_at, repo_host, repo_path, notes`,
		string(b.Owner), string(b.Name), nullText(b.Host), string(b.State), nullText(b.Task), int64(b.SleepAfter/time.Second), b.CreatedAt, b.ChangedAt, string(b.Repo.Host), string(b.Repo.Path))
	if err != nil {
		return domain.Box{}, fmt.Errorf("make box: %w", err)
	}
	made, err := pgx.CollectExactlyOneRow(rows, scanBox)
	if err != nil {
		return domain.Box{}, unique(err, "make box "+string(b.Name)+" of "+string(b.Owner), domain.ErrExists)
	}
	return made, nil
}

func (s *Store) BoxByKey(ctx context.Context, key domain.TaskID) (domain.Box, error) {
	return s.oneBox(ctx, "WHERE key = $1", string(key))
}

func (s *Store) BoxNamed(ctx context.Context, owner domain.Person, name domain.BoxName) (domain.Box, error) {
	return s.oneBox(ctx, "WHERE owner = $1 AND name = $2 ORDER BY state = 'deleted', id DESC LIMIT 1", string(owner), string(name))
}

func (s *Store) Boxes(ctx context.Context, owner domain.Person) ([]domain.Box, error) {
	return s.boxRows(ctx, "WHERE owner = $1 ORDER BY name", string(owner))
}

func (s *Store) BoxesOn(ctx context.Context, host domain.RunnerID) ([]domain.Box, error) {
	return s.boxRows(ctx, "WHERE machine_id = $1 ORDER BY id", string(host))
}

func (s *Store) changeBox(ctx context.Context, what, set string, key domain.TaskID, args ...any) error {
	n, err := s.exec(ctx, what, "UPDATE boxes SET "+set+" WHERE key = $1", append([]any{string(key)}, args...)...)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%s %s: %w", what, key, domain.ErrNotFound)
	}
	return nil
}

func (s *Store) SetBoxState(ctx context.Context, key domain.TaskID, host domain.RunnerID, state domain.HeldBoxState, at time.Time) error {
	return s.changeBox(ctx, "set box state", "machine_id = $2, state = $3, changed_at = $4", key, nullText(host), string(state), at)
}

// ClaimBox is one compare-and-set, so two tasks that start in one Box at once cannot both take it.
func (s *Store) ClaimBox(ctx context.Context, key, task domain.TaskID, at time.Time) error {
	n, err := s.exec(ctx, "claim box", "UPDATE boxes SET task_id = $2, holds = holds + 1, changed_at = $3 WHERE key = $1 AND $2::text <> '' AND task_id IS NULL AND state IN ('running', 'asleep')", string(key), string(task), at)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("claim box %s for task %s: %w", key, task, domain.ErrNotFound)
	}
	return nil
}

func (s *Store) FreeBox(ctx context.Context, key, task domain.TaskID, at time.Time) error {
	n, err := s.exec(ctx, "free box", "UPDATE boxes SET task_id = NULL, holds = holds + 1, changed_at = $3, used_at = GREATEST(used_at, $3) WHERE key = $1 AND task_id = $2", string(key), string(task), at)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("free box %s from task %s: %w", key, task, domain.ErrNotFound)
	}
	return nil
}

func (s *Store) QueuedIn(ctx context.Context, host domain.RunnerID) ([]domain.Task, error) {
	rows, err := s.db.Query(ctx, selectTask+"WHERE state = 'queued' AND box_id IN (SELECT id FROM boxes WHERE machine_id = $1) ORDER BY created_at, id", string(host))
	if err != nil {
		return nil, fmt.Errorf("queued in the Boxes of %s: %w", host, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Task, error) { return scanTask(r) })
	if err != nil {
		return nil, fmt.Errorf("queued in the Boxes of %s: %w", host, err)
	}
	return out, nil
}

func (s *Store) NoteBoxUse(ctx context.Context, key domain.TaskID, at time.Time) error {
	return s.changeBox(ctx, "note box use", "used_at = GREATEST(used_at, $2)", key, at)
}

func (s *Store) NoteHeldBox(ctx context.Context, key domain.TaskID, host domain.RunnerID, phase string, n domain.BoxNote) error {
	n.At = n.At.UTC().Truncate(time.Microsecond)
	done, err := s.exec(ctx, "note box", `UPDATE boxes SET notes = CASE WHEN (notes->$3->>'at')::timestamptz >= $5 THEN notes ELSE notes || jsonb_build_object($3::text, $4::jsonb) END
		WHERE key = $1 AND machine_id = $2`, string(key), string(host), phase, n, n.At)
	if err != nil {
		return err
	}
	if done == 0 {
		return fmt.Errorf("note box %s on %s: %w", key, host, domain.ErrNotFound)
	}
	return nil
}

// DeleteBox deletes the Box's row and every version of its own lines at once, so no later Box finds them.
func (s *Store) DeleteBox(ctx context.Context, key domain.TaskID) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM boxes WHERE key = $1", string(key))
		if err != nil {
			return fmt.Errorf("delete box %s: %w", key, err)
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("delete box %s: %w", key, domain.ErrNotFound)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM task_specs WHERE file = $1", domain.BoxSpecFile(key)); err != nil {
			return fmt.Errorf("delete the lines of box %s: %w", key, err)
		}
		return nil
	})
	return err //nolint:wrapcheck // each step names the Box
}

func (s *Store) MoveBox(ctx context.Context, key domain.TaskID, from, to domain.HeldBoxState, reason string, at time.Time) error {
	n, err := s.exec(ctx, "move box", "UPDATE boxes SET state = $3, reason = $4, changed_at = $5 WHERE key = $1 AND state = $2", string(key), string(from), string(to), reason, at)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("move box %s from %s: %w", key, from, domain.ErrNotFound)
	}
	return nil
}

func (s *Store) AllBoxes(ctx context.Context) ([]domain.Box, error) {
	return s.boxRows(ctx, "ORDER BY owner, name")
}
