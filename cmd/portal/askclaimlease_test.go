package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// A decider killed after its claim and before its answer holds the ask while its lease runs on the database's clock, and
// no longer: one killed decider's lease is the whole lease, the other's runs out at once.
func TestADeciderKilledAfterItsClaimHoldsTheAskOnlyUntilItsLeaseRunsOut(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	killed := func(ask domain.Ask, lease time.Duration) {
		t.Helper()
		if c, _, err := r.db.ClaimDecision(context.Background(), "", ask.ID, lease); err != nil || c.Until.IsZero() {
			t.Fatalf("claim for %v: %v, %v", lease, c, err)
		}
	}
	running, ranOut := r.proposal(), r.proposal()
	killed(running, decideLease)
	killed(ranOut, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if _, err := r.decide(running, domain.DropAnswer); !errors.Is(err, errDecidingNow) {
		t.Errorf("a Drop while the killed claim runs: %v, want %v", err, errDecidingNow)
	}
	if got, err := r.decide(ranOut, domain.DropAnswer); err != nil || got.Answer != domain.DropAnswer {
		t.Errorf("a Drop once the killed claim ran out: %+v, %v; want it dropped", got, err)
	}
}
