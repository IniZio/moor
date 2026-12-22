package main

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) upCalls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.upped)
}

// A Box start a runner restart cut after Docker made the Box, or after it started it, leaves the Box created or running
// but not brought up. The start the portal asks again brings it up as a first start does, and runs no setup twice.
func TestABoxStartAskedAgainAfterACutBringsTheBoxUpAsAFirstStartDoes(t *testing.T) {
	for _, left := range []string{"created", "running"} {
		t.Run(left, func(t *testing.T) { boxAskedAgainAfterACut(t, left) })
	}
}

func boxAskedAgainAfterACut(t *testing.T, left string) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := askBox(g, s, start); err != nil {
		t.Fatal(err)
	}
	if _, err := g.host.setBox(start.Fence, domain.MainBox, left); err != nil {
		t.Fatal(err)
	}
	before := g.host.upCalls()
	got, err := askBox(g, s, start)
	if err != nil || got.SetupFailed != "" {
		t.Fatalf("the start asked again: %+v, %v", got, err)
	}
	if state := boxState(t, g, "t1"); state != "running" || g.host.upCalls() != before+1 {
		t.Fatalf("the Box left %s is %s after %d ups, want running after one", left, state, g.host.upCalls()-before)
	}
	if n := g.host.ranSetups(); n != 1 {
		t.Fatalf("the setup line ran %d times, want once", n)
	}
}
