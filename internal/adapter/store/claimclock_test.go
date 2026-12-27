package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// backdate makes the claim of kind and key as old as age by the database's clock, as a holder that claimed it then.
func backdate(t *testing.T, s *Store, kind, key string, age time.Duration) {
	t.Helper()
	if _, err := s.db.Exec(context.Background(), "UPDATE deliveries SET updated_at = now() - make_interval(secs => $3) WHERE target_kind = $1 AND target_ref = $2",
		kind, key, age.Seconds()); err != nil {
		t.Fatal(err)
	}
}

// A reply's claim is young or stale by the database's clock, which every replica shares, and not by the clock of the
// portal that makes or reads it: a portal given no time claims and reads at the database's.
func TestAReplyClaimAgesByTheDatabasesClockAlone(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	const key = "reply-slack-EvClock"
	if c, err := s.ClaimReply(ctx, key, time.Time{}); err != nil || c.State != domain.ClaimWon {
		t.Fatalf("the first claim: %+v %v, want it won", c, err)
	}
	if c, err := s.ClaimReply(ctx, key, time.Time{}); err != nil || c.State != domain.ClaimPosting {
		t.Fatalf("a claim just made: %+v %v, want it still young, posting", c, err)
	}
	backdate(t, s, replyClaim, key, domain.ClaimStaleAfter+time.Second)
	if c, err := s.ClaimReply(ctx, key, time.Time{}); err != nil || c.State != domain.ClaimTakenOver {
		t.Errorf("a claim older than %s: %+v %v, want it taken over", domain.ClaimStaleAfter, c, err)
	}
}

// A status's claim is read with the database's clock beside it, so a replica whose own clock is far off still tells a post
// in flight from a lost one by the claim's age on the database.
func TestAStatusClaimIsReadWithTheDatabasesClockBesideIt(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	openedThread(t, s, "1")
	if ok, err := s.ClaimStatus(ctx, slackThread); err != nil || !ok {
		t.Fatalf("ClaimStatus = %v, %v", ok, err)
	}
	const bound = 20 * time.Second
	young, _, err := s.StatusClaim(ctx, slackThread)
	if err != nil || young.Within(young.ReadAt, bound).State != domain.ClaimPosting {
		t.Fatalf("a claim just made: %+v %v, want it posting", young, err)
	}
	backdate(t, s, threadStatus, statusKey(slackThread), bound+time.Second)
	old, _, err := s.StatusClaim(ctx, slackThread)
	if err != nil || old.Within(old.ReadAt, bound).State != domain.ClaimStale {
		t.Errorf("a claim older than %s: %+v %v, want it stale", bound, old, err)
	}
}

// The column the status's timestamp lived in before it was kept as a claim is gone, so no replica reads or writes it.
func TestThreadsHaveNoStatusRefColumn(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	if n := count(t, s, "SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'threads' AND column_name = 'status_ref'"); n != 0 {
		t.Errorf("%d status_ref columns on threads, want none", n)
	}
}
