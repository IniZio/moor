package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// replyClaim is the deliveries kind of a reply's claim: one row per reply key, its external id empty while the claiming
// try posts, domain.ClaimLostMark for a post the surface may have taken, and the reply's address once posted.
const replyClaim = "slack-reply"

// ClaimReply claims the reply of key for this try, or gives the claim another try made. Of two tries at once, on any
// replicas, the primary key lets one claim it.
func (s *Store) ClaimReply(ctx context.Context, key string) (domain.ReplyClaim, error) {
	tag, err := s.db.Exec(ctx, `INSERT INTO deliveries (target_kind, target_ref, external_id, updated_at) VALUES ($1, $2, '', $3)
		ON CONFLICT (target_kind, target_ref) DO NOTHING`, replyClaim, key, time.Now().UTC())
	if err != nil {
		return domain.ReplyClaim{}, fmt.Errorf("claim reply %s: %w", key, err)
	}
	if tag.RowsAffected() == 1 {
		return domain.ReplyClaim{State: domain.ClaimWon}, nil
	}
	var at string
	err = s.db.QueryRow(ctx, "SELECT external_id FROM deliveries WHERE target_kind = $1 AND target_ref = $2", replyClaim, key).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		// The claiming try freed it after a refusal just now: it is still being tried.
		return domain.ReplyClaim{State: domain.ClaimPosting}, nil
	}
	if err != nil {
		return domain.ReplyClaim{}, fmt.Errorf("read the claim of reply %s: %w", key, err)
	}
	return domain.ClaimOf(at), nil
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

// ReleaseReply frees the claim of key while it is still posting, after a refusal that posted nothing.
func (s *Store) ReleaseReply(ctx context.Context, key string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM deliveries WHERE target_kind = $1 AND target_ref = $2 AND external_id = ''", replyClaim, key)
	if err != nil {
		return fmt.Errorf("free the claim of reply %s: %w", key, err)
	}
	return nil
}
