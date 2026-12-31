package main

import (
	"errors"
	"slices"
	"strings"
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

// repoMake is heldMake for shop-web with its setup line.
func repoMake() wire.BoxMake {
	m := heldMake()
	shop := wire.Repo{Host: "github.com", Path: "example-org/shop-web"}
	m.Repo, m.Repos, m.Setup = shop, []wire.RepoStart{{Repo: shop}}, "make setup"
	return m
}

func TestABoxMadeForARepositoryChecksItOutAndSetsItUpAndATaskOnItThenRunsNoSetup(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, repoMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	wantCheckedOutInHeldBox(t, g)
	if setups := g.host.askedSetups(); len(setups) != 1 || setups[0].Task != "box-7" || setups[0].Dir != "shop-web" || setups[0].Line != "make setup" {
		t.Fatalf("the make set up %+v, want make setup in box-7's shop-web", setups)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, inStart(), &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	if setups := g.host.askedSetups(); len(setups) != 1 {
		t.Errorf("a task on the Box's repository ran setup again: %+v", setups)
	}
}

func TestABoxMadeForARepositoryChecksItOutWithItsMakersGitIdentity(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	m := repoMake()
	m.Git = &wire.GitIdentity{Name: "mia-w", Email: "7+mia-w@users.noreply.github.com"}
	if err := call(g.ctx, s, wire.KindBoxMake, m, &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	if co := g.host.asked(); len(co) != 1 || co[0].Git != *m.Git {
		t.Fatalf("checked out %+v, want one checkout with the identity %+v", co, *m.Git)
	}
}

func TestABoxWhoseSetupFailsIsRefusedWithTheLineAndItsLastLines(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "exit 1\nE: no package left-pad"
	s, stop := g.startFake()
	defer stop()
	err := call(g.ctx, s, wire.KindBoxMake, repoMake(), &wire.BoxMakeReply{})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeRefused || !strings.Contains(we.Msg, "make setup") || !strings.HasSuffix(we.Msg, "E: no package left-pad") {
		t.Fatalf("the make gave %v, want it refused with the line and its last lines", err)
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
