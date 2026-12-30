package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func heldMake() wire.BoxMake {
	return wire.BoxMake{Fence: wire.Fence{Task: "box-7", Run: 1, Gen: 1}, Proxies: wire.ProxyAccess{Portal: "http://portal.invalid", BoxToken: "box.t"}}
}

func TestABoxMakeBringsUpTheBoxProxyRelayAndBoxWithNoDeskAndASecondJoinsIt(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	for range 2 {
		if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
			t.Fatal(err)
		}
	}
	var listed wire.TaskListReply
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil || len(listed.Tasks) != 1 {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	var parts []string
	for _, p := range listed.Tasks[0].Parts {
		parts = append(parts, p.Name)
	}
	if want := []string{"boxproxy", "relay", "box"}; !slices.Equal(parts, want) || g.host.ups != 1 {
		t.Fatalf("two box.make left parts %v after %d makes, want %v made once", parts, g.host.ups, want)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: heldMake().Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil || len(listed.Tasks) != 0 {
		t.Fatalf("after task.stop the host lists %+v, %v, want nothing", listed, err)
	}
}
