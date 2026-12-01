package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// KeepLock writes the task's lock unless it has one, and gives the one it has, so every start reads the first.
func (s *Store) KeepLock(ctx context.Context, id domain.TaskID, l domain.Lock) (*domain.Lock, error) {
	b, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("task %s lock: %w", id, err)
	}
	if _, err := s.exec(ctx, "keep task lock", "INSERT INTO task_locks (task_id, lock) VALUES ($1, $2) ON CONFLICT (task_id) DO NOTHING", string(id), b); err != nil {
		return nil, err
	}
	return readLock(ctx, s.db, id)
}

// FillLock sets each field of the task's lock it lacks from what its start ran on. A task with no lock is left as it is.
func (s *Store) FillLock(ctx context.Context, id domain.TaskID, on domain.Started) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return fillLock(ctx, tx, id, on) }); err != nil {
		return fmt.Errorf("fill task %s lock: %w", id, err)
	}
	return nil
}

func fillLock(ctx context.Context, tx pgx.Tx, id domain.TaskID, on domain.Started) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM task_locks WHERE task_id = $1 FOR UPDATE", string(id)); err != nil {
		return fmt.Errorf("hold the lock row: %w", err)
	}
	l, err := readLock(ctx, tx, id)
	if err != nil || l == nil || !l.Fill(on) {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE task_locks SET lock = $2 WHERE task_id = $1", string(id), b); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// LockedImages are the images the locks of live tasks name.
func (s *Store) LockedImages(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT im.name FROM task_locks l JOIN tasks t ON t.id = l.task_id,
		jsonb_each_text(l.lock->'images') AS im(part, name)
		WHERE t.state IN ('waiting', 'starting', 'running', 'delivering') ORDER BY im.name`)
	if err != nil {
		return nil, fmt.Errorf("locked images: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("locked images: %w", err)
	}
	return names, nil
}

// readLock reads the task's lock, nil when it has none yet.
func readLock(ctx context.Context, q querier, id domain.TaskID) (*domain.Lock, error) {
	var b []byte
	err := q.QueryRow(ctx, "SELECT lock FROM task_locks WHERE task_id = $1", string(id)).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("task %s lock: %w", id, err)
	}
	var l domain.Lock
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("task %s lock: %w", id, err)
	}
	return &l, nil
}
