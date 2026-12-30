package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A claim on an open ask holds for its lease on the database's clock: a decider killed after its claim holds the ask
// until the lease runs out, then the next decider claims it. A release frees it at once, only for its own claim, a
// decider whose claim ran out records no answer, and an answer ends the claim. A test makes a lease run out by giving a
// short one, so no statement takes the replica's time.
func TestAClaimOnAnAskHoldsUntilItRunsOutIsReleasedOrAnswered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	ask, err := s.AddAsk(ctx, domain.Ask{
		Key: "k1", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Reword it",
		Spec: &domain.SpecChange{File: "tasks/check.yaml", Base: 1, Text: "name: Check\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := claimer{t: t, s: s, id: ask.ID}
	killed := c.won(10*time.Millisecond, "the first claim")
	time.Sleep(50 * time.Millisecond)
	next := c.won(time.Minute, "a claim once the killed decider's lease ran out")
	c.held("a claim while the next runs")
	c.holds(killed, 0, false, "the killed decider's claim")
	c.holds(next, 30*time.Second, true, "the next claim with 30 s to go")
	c.holds(next, 2*time.Minute, false, "the next claim with 2 min to go")
	c.release(killed)
	c.held("a claim after the killed decider's release of its own ended claim")
	if _, err := s.AnswerHeld(ctx, killed, domain.DropAnswer, "", "Kai"); !errors.Is(err, ErrClaimLost) {
		t.Errorf("the killed decider's answer: %v, want %v", err, ErrClaimLost)
	}
	c.release(next)
	last := c.won(time.Minute, "a claim after a release")
	if got, err := s.AnswerHeld(ctx, last, domain.DropAnswer, "", "Mia"); err != nil || got.Answer != domain.DropAnswer {
		t.Fatalf("the answer under its claim: %+v, %v", got, err)
	}
	if got, held, err := s.ClaimDecision(ctx, "", ask.ID, time.Minute); err != nil || !got.Until.IsZero() || held {
		t.Fatalf("a claim on the answered ask won %+v, held %v (%v); want neither", got, held, err)
	}
	if n := count(t, s, "SELECT count(*) FROM asks WHERE id = $1 AND deciding_until IS NULL", ask.ID); n != 1 {
		t.Errorf("the answer left the claim, want it ended")
	}
}

// claimer claims one ask.
type claimer struct {
	t  *testing.T
	s  *Store
	id int64
}

func (c claimer) won(lease time.Duration, what string) DecisionClaim {
	c.t.Helper()
	got, held, err := c.s.ClaimDecision(context.Background(), "", c.id, lease)
	if err != nil || held || got.Until.IsZero() {
		c.t.Fatalf("%s: %+v, held %v (%v); want it won", what, got, held, err)
	}
	return got
}

func (c claimer) held(what string) {
	c.t.Helper()
	got, held, err := c.s.ClaimDecision(context.Background(), "", c.id, time.Minute)
	if err != nil || !held || !got.Until.IsZero() {
		c.t.Fatalf("%s: %+v, held %v (%v); want it held by the claim before", what, got, held, err)
	}
}

func (c claimer) holds(claim DecisionClaim, need time.Duration, want bool, what string) {
	c.t.Helper()
	if got, err := c.s.HoldsDecision(context.Background(), claim, need); err != nil || got != want {
		c.t.Errorf("%s holds for %v: %v (%v), want %v", what, need, got, err, want)
	}
}

func (c claimer) release(claim DecisionClaim) {
	c.t.Helper()
	if err := c.s.ReleaseDecision(context.Background(), claim); err != nil {
		c.t.Fatal(err)
	}
}

// A decider whose lease ran out, with no other decider claiming the ask since, records no answer and is told its claim
// was lost: the ask stays open for the next.
func TestAnAnswerAfterItsOwnLeaseRanOutWritesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	ask, err := s.AddAsk(ctx, domain.Ask{
		Key: "late", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Reword it",
		Spec: &domain.SpecChange{File: "tasks/check.yaml", Base: 1, Text: "name: Check\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	late := claimer{t: t, s: s, id: ask.ID}.won(10*time.Millisecond, "the claim")
	time.Sleep(50 * time.Millisecond)
	if got, err := s.AnswerHeld(ctx, late, domain.DropAnswer, "", "Kai"); !errors.Is(err, ErrClaimLost) || got.Answered {
		t.Errorf("the late answer: %+v, %v; want %v and the ask open", got, err, ErrClaimLost)
	}
	if n := count(t, s, "SELECT count(*) FROM asks WHERE id = $1 AND answer IS NULL", ask.ID); n != 1 {
		t.Errorf("the late answer was written, want none")
	}
}
