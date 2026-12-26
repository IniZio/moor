package slack_test

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// still is a source whose every draw from a range is its lowest value, so a socket on it waits its plain backoff.
type still struct{}

func (still) Uint64() uint64 { return 1 }

// Two replicas whose links drop at the same moments wait different spells before each new try, so they never reconnect
// at the same instants.
func TestTwoSocketsWithTheSameFailuresReconnectAtDifferentInstants(t *testing.T) {
	t.Parallel()
	one, two := reconnects(t, 1), reconnects(t, 2)
	if len(one) != 6 || len(two) != 6 {
		t.Fatalf("tries at %v and %v, want six each", one, two)
	}
	for n := range one {
		if one[n] == two[n] {
			t.Errorf("both sockets try again at %v after the drops, want them apart", one[n])
		}
	}
}

// reconnects runs a socket on a source seeded with seed against a Slack that drops every link, and gives the instants
// of its six tries after the first. Each spell is the backoff and at most half again.
func reconnects(t *testing.T, seed uint64) []time.Duration {
	t.Helper()
	api, _ := dropper(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &waits{stopAfter: 6, stop: cancel}
	s := &slack.Socket{
		API: api, Token: func(context.Context) (string, error) { return slacktest.AppToken, nil }, Handle: ignore,
		Backoff: bounds, Wait: w.wait, Rand: rand.New(rand.NewPCG(seed, seed)),
	}
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var at time.Duration
	var instants []time.Duration
	for attempt, d := range w.asked() {
		if base := bounds.Delay(attempt); d < base || d > base+base/2 {
			t.Errorf("seed %d waited %v before try %d, want between %v and %v", seed, d, attempt+1, base, base+base/2)
		}
		at += d
		instants = append(instants, at)
	}
	return instants
}
