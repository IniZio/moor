package store

import (
	"cmp"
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

// ClaimReply claims the reply of key for this try at now, or gives the claim another try made. A zero now is the
// database's clock, which every replica shares, so a portal whose clock is off claims and reads as the others do. Of two
// tries at once, on any replicas, the primary key lets one claim it. A claim found stale is taken over by one try: its
// update holds the claimed time it read, so of two tries at once only the first finds it still stale.
func (s *Store) ClaimReply(ctx context.Context, key string, now time.Time) (domain.Claim, error) {
	won, err := s.claim(ctx, replyClaim, key, now)
	if err != nil {
		return domain.Claim{}, err
	}
	if won {
		return domain.Claim{State: domain.ClaimWon}, nil
	}
	row, found, err := s.claimRow(ctx, replyClaim, key)
	if err != nil || !found {
		// Not found: the claiming try freed it after a refusal just now, so it is still being tried.
		return domain.Claim{State: domain.ClaimPosting}, err
	}
	c := row.Within(cmp.Or(now, row.ReadAt), domain.ClaimStaleAfter)
	if c.State != domain.ClaimStale {
		return c, nil
	}
	return s.takeOver(ctx, key, row.ClaimedAt, now)
}

// takeOver claims the stale claim of key that was claimed at claimed for this try at now, unless another try took it
// over first. A zero now is the database's clock.
func (s *Store) takeOver(ctx context.Context, key string, claimed, now time.Time) (domain.Claim, error) {
	tag, err := s.db.Exec(ctx, `UPDATE deliveries SET updated_at = COALESCE($4, now()) WHERE target_kind = $1 AND target_ref = $2
		AND external_id = '' AND updated_at = $3`, replyClaim, key, claimed, stamp(now))
	if err != nil {
		return domain.Claim{}, fmt.Errorf("take over the claim of reply %s: %w", key, err)
	}
	if tag.RowsAffected() == 1 {
		return domain.Claim{State: domain.ClaimTakenOver}, nil
	}
	return domain.Claim{State: domain.ClaimPosting}, nil
}

// PostedReply keeps where the reply of key was posted.
func (s *Store) PostedReply(ctx context.Context, key, at string) error {
	_, err := s.markClaim(ctx, replyClaim, key, at)
	return err
}

// LostReply keeps that the post of key may have been taken with no answer, so no try posts it again.
func (s *Store) LostReply(ctx context.Context, key string) error {
	_, err := s.markClaim(ctx, replyClaim, key, domain.ClaimLostMark)
	return err
}

// ReleaseReply frees the claim of key while it is still unconfirmed, after a refusal or a call that sent nothing.
func (s *Store) ReleaseReply(ctx context.Context, key string) error {
	return s.releaseClaim(ctx, replyClaim, key)
}

// stamp is the time a claim's row is written with: now, or nil for the database's clock, which now() reads in the same
// statement, so no portal's clock is in a claim's age.
func stamp(now time.Time) any {
	if now.IsZero() {
		return nil
	}
	return now.UTC()
}

// claim claims key of kind at now, and says whether this call did: of any number at once, on any replicas, one does. A
// zero now is the database's clock. The claims of every kind are one row of deliveries each, which holds a
// domain.ClaimRow.
func (s *Store) claim(ctx context.Context, kind, key string, now time.Time) (bool, error) {
	tag, err := s.db.Exec(ctx, `INSERT INTO deliveries (target_kind, target_ref, external_id, updated_at) VALUES ($1, $2, '', COALESCE($3, now()))
		ON CONFLICT (target_kind, target_ref) DO NOTHING`, kind, key, stamp(now))
	if err != nil {
		return false, fmt.Errorf("claim %s %s: %w", kind, key, err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) claimRow(ctx context.Context, kind, key string) (domain.ClaimRow, bool, error) {
	var row domain.ClaimRow
	err := s.db.QueryRow(ctx, "SELECT external_id, updated_at, now() FROM deliveries WHERE target_kind = $1 AND target_ref = $2", kind, key).
		Scan(&row.At, &row.ClaimedAt, &row.ReadAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("read the claim of %s %s: %w", kind, key, err)
	}
	return row, true, nil
}

// markClaim keeps where the post of a claim landed, or domain.ClaimLostMark, and says whether it did: only an
// unconfirmed claim takes one, so a late or repeated mark never overwrites the first.
func (s *Store) markClaim(ctx context.Context, kind, key, at string) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE deliveries SET external_id = $3, updated_at = now() WHERE target_kind = $1 AND target_ref = $2
		AND external_id = ''`, kind, key, at)
	if err != nil {
		return false, fmt.Errorf("keep the claim of %s %s: %w", kind, key, err)
	}
	return tag.RowsAffected() == 1, nil
}

// releaseClaim frees an unconfirmed claim, so a later try may post.
func (s *Store) releaseClaim(ctx context.Context, kind, key string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM deliveries WHERE target_kind = $1 AND target_ref = $2 AND external_id = ''", kind, key)
	if err != nil {
		return fmt.Errorf("free the claim of %s %s: %w", kind, key, err)
	}
	return nil
}
