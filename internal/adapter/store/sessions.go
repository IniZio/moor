package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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

// ExpiredSessions names the tasks whose saved session was last saved before the given time, oldest first, at most limit.
func (s *Store) ExpiredSessions(ctx context.Context, before time.Time, limit int) ([]domain.TaskID, error) {
	rows, err := s.db.Query(ctx, "SELECT task_id FROM task_sessions WHERE saved_at < $1 ORDER BY saved_at, task_id LIMIT $2", before, limit)
	if err != nil {
		return nil, fmt.Errorf("list the expired sessions: %w", err)
	}
	defer rows.Close()
	var ids []domain.TaskID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read an expired session: %w", err)
		}
		ids = append(ids, domain.TaskID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the expired sessions: %w", err)
	}
	return ids, nil
}

// DeleteExpiredSession removes the task's saved session when it was last saved before the given time, and says whether
// this call removed it. The test and the removal are one statement, so a save that replaced the row since a listing keeps
// it, and of two sweeps of one row exactly one says true.
func (s *Store) DeleteExpiredSession(ctx context.Context, id domain.TaskID, before time.Time) (bool, error) {
	tag, err := s.db.Exec(ctx, "DELETE FROM task_sessions WHERE task_id = $1 AND saved_at < $2", string(id), before)
	if err != nil {
		return false, fmt.Errorf("delete the expired session of %s: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}
