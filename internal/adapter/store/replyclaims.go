package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// replyClaim is the deliveries kind of a reply's claim: one row per reply key, which holds a domain.ClaimRow. Its
// external id is empty until the post is confirmed, then domain.ClaimLostMark or the reply's address. Its updated_at is
// when the holder claimed it while the external id is empty.
const replyClaim = "slack-reply"

// ClaimReply claims the reply of key for this try at now, or gives the claim another try made. Of two tries at once, on
// any replicas, the primary key lets one claim it. A claim found stale is taken over by one try: its update holds the
// claimed time it read, so of two tries at once only the first finds it still stale.
func (s *Store) ClaimReply(ctx context.Context, key string, now time.Time) (domain.ReplyClaim, error) {
	tag, err := s.db.Exec(ctx, `INSERT INTO deliveries (target_kind, target_ref, external_id, updated_at) VALUES ($1, $2, '', $3)
		ON CONFLICT (target_kind, target_ref) DO NOTHING`, replyClaim, key, now.UTC())
	if err != nil {
		return domain.ReplyClaim{}, fmt.Errorf("claim reply %s: %w", key, err)
	}
	if tag.RowsAffected() == 1 {
		return domain.ReplyClaim{State: domain.ClaimWon}, nil
	}
	row, found, err := s.claimRow(ctx, key)
	if err != nil || !found {
		// Not found: the claiming try freed it after a refusal just now, so it is still being tried.
		return domain.ReplyClaim{State: domain.ClaimPosting}, err
	}
	c := row.Claim(now)
	if c.State != domain.ClaimStale {
		return c, nil
	}
	return s.takeOver(ctx, key, row.ClaimedAt, now)
}

// takeOver claims the stale claim of key that was claimed at claimed for this try at now, unless another try took it
// over first.
func (s *Store) takeOver(ctx context.Context, key string, claimed, now time.Time) (domain.ReplyClaim, error) {
	tag, err := s.db.Exec(ctx, `UPDATE deliveries SET updated_at = $4 WHERE target_kind = $1 AND target_ref = $2
		AND external_id = '' AND updated_at = $3`, replyClaim, key, claimed, now.UTC())
	if err != nil {
		return domain.ReplyClaim{}, fmt.Errorf("take over the claim of reply %s: %w", key, err)
	}
	if tag.RowsAffected() == 1 {
		return domain.ReplyClaim{State: domain.ClaimTakenOver}, nil
	}
	return domain.ReplyClaim{State: domain.ClaimPosting}, nil
}

func (s *Store) claimRow(ctx context.Context, key string) (domain.ClaimRow, bool, error) {
	var row domain.ClaimRow
	err := s.db.QueryRow(ctx, "SELECT external_id, updated_at FROM deliveries WHERE target_kind = $1 AND target_ref = $2", replyClaim, key).
		Scan(&row.At, &row.ClaimedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("read the claim of reply %s: %w", key, err)
	}
	return row, true, nil
}

// PostedReply keeps where the reply of key was posted.
func (s *Store) PostedReply(ctx context.Context, key, at string) error {
	return s.markReply(ctx, key, at)
}

// LostReply keeps that the post of key may have been taken with no answer, so no try posts it again.
func (s *Store) LostReply(ctx context.Context, key string) error {
	return s.markReply(ctx, key, domain.ClaimLostMark)
}

func (s *Store) markReply(ctx context.Context, key, at string) error {
	_, err := s.db.Exec(ctx, "UPDATE deliveries SET external_id = $3, updated_at = $4 WHERE target_kind = $1 AND target_ref = $2",
		replyClaim, key, at, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("keep the claim of reply %s: %w", key, err)
	}
	return nil
}

// ReleaseReply frees the claim of key while it is still unconfirmed, after a refusal or a call that sent nothing.
func (s *Store) ReleaseReply(ctx context.Context, key string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM deliveries WHERE target_kind = $1 AND target_ref = $2 AND external_id = ''", replyClaim, key)
	if err != nil {
		return fmt.Errorf("free the claim of reply %s: %w", key, err)
	}
	return nil
}
