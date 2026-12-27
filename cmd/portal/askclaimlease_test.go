package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// A decider killed after its claim and before its answer holds the ask while its lease runs, and no longer: the clock
// of each killed decider is set back so one lease ran out and one did not.
func TestADeciderKilledAfterItsClaimHoldsTheAskOnlyUntilItsLeaseRunsOut(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	lease := decideWithin + decideMargin
	killed := func(ask domain.Ask, at time.Time) {
		t.Helper()
		if until, _, err := r.db.ClaimDecision(context.Background(), "", ask.ID, at, lease); err != nil || until.IsZero() {
			t.Fatalf("claim at %v: %v, %v", at, until, err)
		}
	}
	running, ranOut := r.proposal(), r.proposal()
	killed(running, time.Now().Add(-lease+10*time.Second))
	killed(ranOut, time.Now().Add(-lease-time.Second))
	if _, err := r.decide(running, domain.DropAnswer); !errors.Is(err, errDecidingNow) {
		t.Errorf("a Drop while the killed claim runs: %v, want %v", err, errDecidingNow)
	}
	if got, err := r.decide(ranOut, domain.DropAnswer); err != nil || got.Answer != domain.DropAnswer {
		t.Errorf("a Drop once the killed claim ran out: %+v, %v; want it dropped", got, err)
	}
}
