package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

// countedLinks counts the link states a front keeps, and holds the last.
type countedLinks struct {
	surfaceLinks
	n    atomic.Int32
	last atomic.Pointer[string]
}

func (c *countedLinks) SetSurfaceLink(ctx context.Context, surface, reason string, at time.Time) error {
	c.n.Add(1)
	c.last.Store(&reason)
	return c.surfaceLinks.SetSurfaceLink(ctx, surface, reason, at) //nolint:wrapcheck // the store names the surface
}

// countedReads counts the passes that look for kept deliveries.
type countedReads struct {
	inbound.SaidStore
	n *atomic.Int32
}

func (c countedReads) UnreadInbound(ctx context.Context, source domain.EventSource, limit int) ([]domain.InboundEvent, error) {
	c.n.Add(1)
	return c.SaidStore.UnreadInbound(ctx, source, limit) //nolint:wrapcheck // the store names the source
}

// With no app-level token a replica reads the secret once and keeps the reason once, then looks for kept deliveries
// never and keeps nothing more, however often its passes would tick.
func TestWithNoAppLevelTokenAReplicaReadsOnceAndThenNothing(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	var reads atomic.Int32
	p := r.replica(func(s inbound.SaidStore) inbound.SaidStore { return countedReads{s, &reads} })
	var tokens atomic.Int32
	p.front.sock.Token = func(context.Context) (string, error) { tokens.Add(1); return "", domain.ErrNotFound }
	links := &countedLinks{surfaceLinks: p.db}
	p.front.links = links
	p.front.readEvery, p.front.linkEvery = time.Millisecond, time.Millisecond
	stopped := runFront(t, p.front)
	time.Sleep(100 * time.Millisecond)
	stopped()
	if n := tokens.Load(); n != 1 {
		t.Errorf("the secret was read %d times, want once", n)
	}
	if n := links.n.Load(); n != 1 {
		t.Errorf("the link state was kept %d times, want once", n)
	}
	if n := reads.Load(); n != 0 {
		t.Errorf("kept deliveries were looked for %d times, want never with no socket", n)
	}
	if n := r.fake.Count("apps.connections.open"); n != 0 {
		t.Errorf("Slack was called %d times with no token, want never", n)
	}
}

// A secret added later is found by the slow look, and the socket opens.
func TestAnAppLevelTokenAddedLaterOpensTheSocket(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	var added atomic.Bool
	p.front.sock.Token = func(context.Context) (string, error) {
		if !added.Load() {
			return "", domain.ErrNotFound
		}
		return slacktest.AppToken, nil
	}
	var asked atomic.Int64
	p.front.wait = func(ctx context.Context, d time.Duration) bool {
		asked.Store(int64(d))
		added.Store(true)
		return ctx.Err() == nil
	}
	runFront(t, p.front)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link once the token was added")
	}
	if got := time.Duration(asked.Load()); got != slackAbsentEvery {
		t.Errorf("looked again after %v, want %v", got, slackAbsentEvery)
	}
}
