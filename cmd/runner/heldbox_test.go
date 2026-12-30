package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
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
	if parts := listedParts(t, g, s); !slices.Equal(parts, heldPartNames) || g.host.ups != 1 {
		t.Fatalf("two box.make left parts %v after %d makes, want %v made once", parts, g.host.ups, heldPartNames)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: heldMake().Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if parts := listedParts(t, g, s); len(parts) != 0 {
		t.Fatalf("after task.stop the host lists %v, want nothing", parts)
	}
}

// listedParts are the parts of every task the runner lists.
func listedParts(t *testing.T, g *rig, s *link.Session) []string {
	t.Helper()
	var listed wire.TaskListReply
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, lt := range listed.Tasks {
		for _, p := range lt.Parts {
			parts = append(parts, p.Name)
		}
	}
	return parts
}
