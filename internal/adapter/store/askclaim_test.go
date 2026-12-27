package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A claim on an open ask holds for its lease on the clock its decider gives: a decider killed after its claim holds the
// ask until the lease runs out, then the next decider claims it. A release frees it at once, only for its own claim, and
// an answer ends it.
func TestAClaimOnAnAskHoldsUntilItRunsOutIsReleasedOrAnswered(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	ask, err := s.AddAsk(ctx, domain.Ask{
		Key: "k1", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Reword it",
		Spec: &domain.SpecChange{File: "tasks/check.yaml", Base: 1, Text: "name: Check\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t0, lease := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), time.Minute
	c := claimer{t: t, s: s, id: ask.ID, lease: lease}
	killed := c.won(t0, "the first claim")
	c.held(t0.Add(lease-time.Microsecond), "a claim before the lease ran out")
	next := c.won(t0.Add(lease), "a claim once the killed decider's lease ran out")
	c.release(killed)
	c.held(t0.Add(lease+time.Second), "a claim after the killed decider's release of its own ended claim")
	c.release(next)
	c.won(t0.Add(lease+time.Second), "a claim after a release")
	if _, err := s.AnswerAsk(ctx, "", ask.ID, domain.DropAnswer, "", "Mia"); err != nil {
		t.Fatal(err)
	}
	if until, held, err := s.ClaimDecision(ctx, "", ask.ID, t0.Add(lease+2*time.Second), lease); err != nil || !until.IsZero() || held {
		t.Fatalf("a claim on the answered ask won until %v, held %v (%v); want neither", until, held, err)
	}
	if n := count(t, s, "SELECT count(*) FROM asks WHERE id = $1 AND deciding_until IS NULL", ask.ID); n != 1 {
		t.Errorf("the answer left the claim, want it ended")
	}
}

// claimer claims one ask on a clock the test gives.
type claimer struct {
	t     *testing.T
	s     *Store
	id    int64
	lease time.Duration
}

func (c claimer) won(at time.Time, what string) time.Time {
	c.t.Helper()
	until, held, err := c.s.ClaimDecision(context.Background(), "", c.id, at, c.lease)
	if err != nil || held || !until.Equal(at.Add(c.lease)) {
		c.t.Fatalf("%s: until %v, held %v (%v); want it won until %v", what, until, held, err, at.Add(c.lease))
	}
	return until
}

func (c claimer) held(at time.Time, what string) {
	c.t.Helper()
	until, held, err := c.s.ClaimDecision(context.Background(), "", c.id, at, c.lease)
	if err != nil || !held || !until.IsZero() {
		c.t.Fatalf("%s: until %v, held %v (%v); want it held by the claim before", what, until, held, err)
	}
}

func (c claimer) release(until time.Time) {
	c.t.Helper()
	if err := c.s.ReleaseDecision(context.Background(), "", c.id, until); err != nil {
		c.t.Fatal(err)
	}
}
