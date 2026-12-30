package main

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

func TestARealHeldBoxRunsItsProxyRelayAndBoxWithNoDeskAndItsStopLeavesNothing(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	m := wire.BoxMake{Fence: wire.Fence{Task: "box-7", Run: 1, Gen: 1}, Proxies: h.start.Proxies, Images: h.start.Images}
	if err := call(g.ctx, s, wire.KindBoxMake, m, &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	if n := len(running(t, prefix)); n != len(heldPartNames) {
		t.Fatalf("%d containers running after box.make, want the %d of %v", n, len(heldPartNames), heldPartNames)
	}
	for _, part := range []string{"desk", "deskproxy"} {
		if got := dockerLines(t, "ps", "-a", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.part="+part); len(got) != 0 {
			t.Fatalf("a held Box has a %s: %v", part, got)
		}
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: m.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}
