package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SaveSession writes the task's one saved session unless the one it holds is of a newer run, and says whether it wrote.
func (s *Store) SaveSession(ctx context.Context, ss domain.SavedSession) (bool, error) {
	files, err := json.Marshal(ss.Files)
	if err != nil {
		return false, fmt.Errorf("the session files of %s: %w", ss.Task, err)
	}
	tag, err := s.db.Exec(ctx, `INSERT INTO task_sessions (task_id, harness, run, files, saved_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (task_id) DO UPDATE SET harness = $2, run = $3, files = $4, saved_at = $5
		WHERE task_sessions.run <= EXCLUDED.run`,
		string(ss.Task), ss.Harness, ss.Run, files, ss.SavedAt)
	if err != nil {
		return false, fmt.Errorf("save the session of %s: %w", ss.Task, err)
	}
	return tag.RowsAffected() == 1, nil
}

// SavedSession reads the task's saved session, false when it has none.
func (s *Store) SavedSession(ctx context.Context, id domain.TaskID) (domain.SavedSession, bool, error) {
	ss := domain.SavedSession{Task: id}
	var files []byte
	err := s.db.QueryRow(ctx, "SELECT harness, run, files, saved_at FROM task_sessions WHERE task_id = $1", string(id)).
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
