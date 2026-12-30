package store

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// Two replicas that find one stale claim at once each try to take it over in their own transaction: one does.
func TestTwoReplicasTakingOverAStaleReplyClaimOneWins(t *testing.T) {
	t.Parallel()
	dsn := pgtest.DSN(t)
	replicas := []*Store{openStore(t, dsn), openStore(t, dsn)}
	ctx := context.Background()
	claimed := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	later := claimed.Add(domain.ClaimStaleAfter)
	for i := range 20 {
		key := "reply-slack-Ev" + strconv.Itoa(i)
		if c, err := replicas[0].ClaimReply(ctx, key, claimed); err != nil || c.State != domain.ClaimWon {
			t.Fatalf("the claim of the replica that dies: %+v %v", c, err)
		}
		if c, err := replicas[1].ClaimReply(ctx, key, later.Add(-time.Second)); err != nil || c.State != domain.ClaimPosting {
			t.Fatalf("before it is stale: %+v %v, want it posting", c, err)
		}
		got := claimAtOnce(t, replicas, key, later)
		if slices.Sort(got); !slices.Equal(got, []domain.ClaimState{domain.ClaimTakenOver, domain.ClaimPosting}) {
			t.Errorf("key %s: %v, want one replica to take it over and the other to find it posting", key, got)
		}
	}
}

// claimAtOnce has each replica claim key at now at the same time, and gives what each found.
func claimAtOnce(t *testing.T, replicas []*Store, key string, now time.Time) []domain.ClaimState {
	t.Helper()
	var wg sync.WaitGroup
	got := make([]domain.ClaimState, len(replicas))
	for j, s := range replicas {
		wg.Go(func() {
			c, err := s.ClaimReply(context.Background(), key, now)
			if err != nil {
				t.Error(err)
			}
			got[j] = c.State
		})
	}
	wg.Wait()
	return got
}

// A claim confirmed with its address, or kept as lost, is never stale.
func TestAConfirmedReplyClaimIsNeverTakenOver(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx := context.Background()
	claimed := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for key, keep := range map[string]func(string) error{
		"reply-posted": func(k string) error { return s.PostedReply(ctx, k, "https://x.slack.com/archives/C1/p1") },
		"reply-lost":   func(k string) error { return s.LostReply(ctx, k) },
	} {
		if _, err := s.ClaimReply(ctx, key, claimed); err != nil {
			t.Fatal(err)
		}
		if err := keep(key); err != nil {
			t.Fatal(err)
		}
		c, err := s.ClaimReply(ctx, key, claimed.Add(time.Hour))
		if err != nil || c.State == domain.ClaimTakenOver || c.State == domain.ClaimPosting {
			t.Errorf("%s an hour on: %+v %v, want it kept", key, c, err)
		}
	}
}
