package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

var specHosts = []wire.EtcHost{{Name: "api.shop.test", Addr: "box"}, {Name: "db.shop.test", Addr: "10.9.8.7"}}

func TestABoxMadeByABoxStartGetsTheSpecsHostsAndAWokenOneGetsThemAgain(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	var got wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start), EtcHosts: specHosts}, &got); err != nil || !got.Created {
		t.Fatalf("the first Box start answered %+v, %v", got, err)
	}
	if len(g.host.upped) == 0 || !slices.Equal(g.host.upped[len(g.host.upped)-1].EtcHosts, specHosts) {
		t.Fatalf("the Box was made with %+v, want the spec's hosts", g.host.upped)
	}
	stopBox(t, g, s, start.Fence)
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, EtcHosts: specHosts}, &got); err != nil || !got.Started {
		t.Fatalf("waking the Box answered %+v, %v", got, err)
	}
	if woke := g.host.hostsWritten(); len(woke) != 1 || !slices.Equal(woke[0], specHosts) {
		t.Fatalf("the woken Box was given %+v, want the spec's hosts again", woke)
	}
}

func TestATaskThatMakesItsBoxWithTheTaskGetsTheSpecsHostsInThatBox(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := startMsg("t1", 1, 1)
	start.EtcHosts = specHosts
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if len(g.host.upped) == 0 || !slices.Equal(g.host.upped[0].EtcHosts, specHosts) {
		t.Fatalf("the task's Box was made with %+v, want the spec's hosts", g.host.upped)
	}
}
