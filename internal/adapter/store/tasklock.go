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

// RecordClone records in the task's lock the work tree of repo a forge clone checked out at commit, once. A task
// with no lock is not found, and a repository the lock records at another commit is refused.
func (s *Store) RecordClone(ctx context.Context, id domain.TaskID, repo domain.Repo, commit domain.Commit) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return recordClone(ctx, tx, id, repo, commit) }); err != nil {
		return fmt.Errorf("record the clone of %s in task %s: %w", repo, id, err)
	}
	return nil
}

func recordClone(ctx context.Context, tx pgx.Tx, id domain.TaskID, repo domain.Repo, commit domain.Commit) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM task_locks WHERE task_id = $1 FOR UPDATE", string(id)); err != nil {
		return fmt.Errorf("hold the lock row: %w", err)
	}
	l, err := readLock(ctx, tx, id)
	if err != nil {
		return err
	}
	if l == nil {
		return fmt.Errorf("no lock: %w", domain.ErrNotFound)
	}
	if changed, err := l.Cloned(repo, commit); err != nil || !changed {
		return err //nolint:wrapcheck // the lock names the repository
	}
	return writeLock(ctx, tx, id, l)
}

func writeLock(ctx context.Context, tx pgx.Tx, id domain.TaskID, l *domain.Lock) error {
	b, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE task_locks SET lock = $2 WHERE task_id = $1", string(id), b); err != nil {
		return fmt.Errorf("write: %w", err)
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
	return writeLock(ctx, tx, id, l)
}

func (s *Store) LockedImages(ctx context.Context) ([]string, error) {
	var live []string
	for st := domain.Queued; st <= domain.Cancelled; st++ {
		if st.Live() {
			live = append(live, st.String())
		}
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT im.name FROM task_locks l JOIN tasks t ON t.id = l.task_id,
		jsonb_each_text(l.lock->'images') AS im(part, name)
		WHERE t.state = ANY($1) ORDER BY im.name`, live)
	if err != nil {
		return nil, fmt.Errorf("locked images: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("locked images: %w", err)
	}
	return names, nil
}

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
