package main

import (
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestAWarmStartGivesTheHostItsWarmState(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	ws := wire.WarmState{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", Commit: "8d1e04"}
	msg := startMsg("t1", 1, 1)
	msg.Warm = &ws
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err != nil {
		t.Fatal(err)
	}
	if got := g.host.warmed(); len(got) != 1 || got[0] == nil || *got[0] != ws {
		t.Fatalf("the host was told %+v, want the start's warm state", got)
	}
}
