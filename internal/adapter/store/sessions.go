package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SaveSession writes the task's one saved session, replacing any before it, and gives the one it replaced.
func (s *Store) SaveSession(ctx context.Context, ss domain.SavedSession) (domain.SavedSession, bool, error) {
	files, err := json.Marshal(ss.Files)
	if err != nil {
		return domain.SavedSession{}, false, fmt.Errorf("the session files of %s: %w", ss.Task, err)
	}
	var was domain.SavedSession
	had := false
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if was, had, err = readSession(ctx, tx, ss.Task, " FOR UPDATE"); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO task_sessions (task_id, harness, run, files, saved_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (task_id) DO UPDATE SET harness = $2, run = $3, files = $4, saved_at = $5`,
			string(ss.Task), ss.Harness, ss.Run, files, ss.SavedAt)
		return err //nolint:wrapcheck // wrapped once below
	})
	if err != nil {
		return domain.SavedSession{}, false, fmt.Errorf("save the session of %s: %w", ss.Task, err)
	}
	return was, had, nil
}

// SavedSession reads the task's saved session, false when it has none.
func (s *Store) SavedSession(ctx context.Context, id domain.TaskID) (domain.SavedSession, bool, error) {
	return readSession(ctx, s.db, id, "")
}

func readSession(ctx context.Context, q querier, id domain.TaskID, lock string) (domain.SavedSession, bool, error) {
	ss := domain.SavedSession{Task: id}
	var files []byte
	err := q.QueryRow(ctx, "SELECT harness, run, files, saved_at FROM task_sessions WHERE task_id = $1"+lock, string(id)).
		Scan(&ss.Harness, &ss.Run, &files, &ss.SavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SavedSession{}, false, nil
	}
	if err == nil {
		err = json.Unmarshal(files, &ss.Files)
	}
	if err != nil {
		return domain.SavedSession{}, false, fmt.Errorf("read the session of %s: %w", id, err)
	}
	ss.SavedAt = ss.SavedAt.UTC()
	return ss, true, nil
}
