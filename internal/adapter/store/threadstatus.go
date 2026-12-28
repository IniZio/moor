package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// threadStatus is the deliveries kind of the message a thread keeps for its status: one claim per thread, as a reply's
// is, which holds its timestamp once posted.
const threadStatus = "thread-status"

func statusKey(k domain.ThreadKey) string { return k.Surface + "/" + k.Ref }

// ClaimStatus takes the right to post a thread's status message, claimed now by the database's clock until KeepStatus
// stores its timestamp. It says whether this call took it: of any number at once, and ever after, one does.
func (s *Store) ClaimStatus(ctx context.Context, k domain.ThreadKey) (bool, error) {
	return s.claim(ctx, threadStatus, statusKey(k), time.Time{})
}

// KeepStatus stores the timestamp of the message a claim posted, and says whether it did: only a claimed thread takes one.
func (s *Store) KeepStatus(ctx context.Context, k domain.ThreadKey, ref string) (bool, error) {
	return s.markClaim(ctx, threadStatus, statusKey(k), ref)
}

// LoseStatus keeps that the thread's message may have been posted and its timestamp is not known, so nothing posts it
// again.
func (s *Store) LoseStatus(ctx context.Context, k domain.ThreadKey) error {
	_, err := s.markClaim(ctx, threadStatus, statusKey(k), domain.ClaimLostMark)
	return err
}

// ReleaseStatus gives back a claim whose post Slack refused, so a later try posts it. Nothing is given back once the
// message's timestamp is kept.
func (s *Store) ReleaseStatus(ctx context.Context, k domain.ThreadKey) error {
	return s.releaseClaim(ctx, threadStatus, statusKey(k))
}

// statusMissingTold is the deliveries kind that keeps, one row per task, that the task was told its thread shows no
// status.
const statusMissingTold = "thread-status-missing-told"

// TellMissingStatus takes the one note that says a task's thread shows no status, and says whether this call took it:
// of any number at once, on any replicas, and ever after, one does.
func (s *Store) TellMissingStatus(ctx context.Context, id domain.TaskID) (bool, error) {
	return s.claim(ctx, statusMissingTold, string(id), time.Time{})
}

// StatusClaim reads the claim on a thread's status, and says whether there is one.
func (s *Store) StatusClaim(ctx context.Context, k domain.ThreadKey) (domain.ClaimRow, bool, error) {
	return s.claimRow(ctx, threadStatus, statusKey(k))
}

// ThreadStatus reads the timestamp of a thread's status message: empty before one was claimed or when there is no such
// thread, and domain.StatusPosting while its claim holds no timestamp.
func (s *Store) ThreadStatus(ctx context.Context, k domain.ThreadKey) (string, error) {
	row, found, err := s.StatusClaim(ctx, k)
	switch {
	case !found:
		return "", err
	case row.At == "" || row.At == domain.ClaimLostMark:
		return domain.StatusPosting, nil
	}
	return row.At, nil
}

// ThreadOfTask finds the thread a task was started on and its status message, and says whether there is one.
func (s *Store) ThreadOfTask(ctx context.Context, id domain.TaskID) (domain.ThreadKey, string, bool, error) {
	var k domain.ThreadKey
	err := s.db.QueryRow(ctx, "SELECT surface, ref FROM threads WHERE task_id = $1", string(id)).Scan(&k.Surface, &k.Ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ThreadKey{}, "", false, nil
	}
	if err != nil {
		return domain.ThreadKey{}, "", false, fmt.Errorf("thread of task %s: %w", id, err)
	}
	ref, err := s.ThreadStatus(ctx, k)
	return k, ref, true, err
}
