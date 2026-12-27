package store

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// askCardClaim is the deliveries kind of a proposal's card in its task's Slack thread: one row per task and ask, whose
// external id is the card's timestamp once posted. pressClaim is the kind of a press of its buttons, one row per
// delivery, so of two passes that read one press, one decides it.
const (
	askCardClaim = "slack-ask-card"
	pressClaim   = "slack-press"
)

// ClaimAskCard takes the right to post the card of key, once on any replica.
func (s *Store) ClaimAskCard(ctx context.Context, key string) (bool, error) {
	return s.claim(ctx, askCardClaim, key, time.Time{})
}

// KeepAskCard keeps the timestamp of the card of key.
func (s *Store) KeepAskCard(ctx context.Context, key, ts string) (bool, error) {
	return s.markClaim(ctx, askCardClaim, key, ts)
}

// LoseAskCard keeps that the card of key may have been posted with no answer, so nothing posts it again.
func (s *Store) LoseAskCard(ctx context.Context, key string) error {
	_, err := s.markClaim(ctx, askCardClaim, key, domain.ClaimLostMark)
	return err
}

// ReleaseAskCard frees the claim of key after Slack did not post it.
func (s *Store) ReleaseAskCard(ctx context.Context, key string) error {
	return s.releaseClaim(ctx, askCardClaim, key)
}

// AskCard is the claim on the card of key, false when none was taken.
func (s *Store) AskCard(ctx context.Context, key string) (domain.ClaimRow, bool, error) {
	return s.claimRow(ctx, askCardClaim, key)
}

// ClaimPress takes the right to decide the press of delivery, once on any replica.
func (s *Store) ClaimPress(ctx context.Context, delivery string) (bool, error) {
	return s.claim(ctx, pressClaim, delivery, time.Time{})
}

// ReleasePress frees the press of delivery after its decision failed, so the next pass tries it again.
func (s *Store) ReleasePress(ctx context.Context, delivery string) error {
	return s.releaseClaim(ctx, pressClaim, delivery)
}
