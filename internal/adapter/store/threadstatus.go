package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// ClaimStatus takes the right to post a thread's status message, which is marked as being posted until KeepStatus stores
// its timestamp. It says whether this call took it: of any number at once, and ever after, one does.
func (s *Store) ClaimStatus(ctx context.Context, k domain.ThreadKey) (bool, error) {
	tag, err := s.db.Exec(ctx, "UPDATE threads SET status_ref = $3 WHERE surface = $1 AND ref = $2 AND status_ref = ''",
		k.Surface, k.Ref, domain.StatusPosting)
	if err != nil {
		return false, fmt.Errorf("claim the status of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return tag.RowsAffected() == 1, nil
}

// KeepStatus stores the timestamp of the message a claim posted, and says whether it did: only a claimed thread takes one.
func (s *Store) KeepStatus(ctx context.Context, k domain.ThreadKey, ref string) (bool, error) {
	tag, err := s.db.Exec(ctx, "UPDATE threads SET status_ref = $3 WHERE surface = $1 AND ref = $2 AND status_ref = $4",
		k.Surface, k.Ref, ref, domain.StatusPosting)
	if err != nil {
		return false, fmt.Errorf("keep the status of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseStatus gives back a claim whose post Slack refused, so a later try posts it. Nothing is given back once the
// message's timestamp is kept.
func (s *Store) ReleaseStatus(ctx context.Context, k domain.ThreadKey) error {
	if _, err := s.db.Exec(ctx, "UPDATE threads SET status_ref = '' WHERE surface = $1 AND ref = $2 AND status_ref = $3",
		k.Surface, k.Ref, domain.StatusPosting); err != nil {
		return fmt.Errorf("release the status of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return nil
}

// ThreadStatus reads the timestamp of a thread's status message: empty before one was claimed or when there is no such
// thread, and domain.StatusPosting while it is being posted.
func (s *Store) ThreadStatus(ctx context.Context, k domain.ThreadKey) (string, error) {
	var ref string
	err := s.db.QueryRow(ctx, "SELECT status_ref FROM threads WHERE surface = $1 AND ref = $2", k.Surface, k.Ref).Scan(&ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("status of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return ref, nil
}

// ThreadOfTask finds the thread a task was started on and its status message, and says whether there is one.
func (s *Store) ThreadOfTask(ctx context.Context, id domain.TaskID) (domain.ThreadKey, string, bool, error) {
	var k domain.ThreadKey
	var ref string
	err := s.db.QueryRow(ctx, "SELECT surface, ref, status_ref FROM threads WHERE task_id = $1", string(id)).Scan(&k.Surface, &k.Ref, &ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ThreadKey{}, "", false, nil
	}
	if err != nil {
		return domain.ThreadKey{}, "", false, fmt.Errorf("thread of task %s: %w", id, err)
	}
	return k, ref, true, nil
}
