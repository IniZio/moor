package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/wire"
)

func partState(t *testing.T, g *rig, task, part string) string {
	t.Helper()
	held, err := g.host.List(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range held {
		for _, p := range h.Parts {
			if h.Fence.Task == task && p.Name == part {
				return p.State
			}
		}
	}
	return "not listed"
}

func askNamed(g *rig, s *link.Session, start wire.TaskStart, name string, fresh bool) (wire.BoxStartReply, error) {
	var got wire.BoxStartReply
	err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Name: name, Fresh: fresh, Spec: specOf(start)}, &got)
	return got, err
}

// namedTask starts a lazy task on a runner with the slots given.
func namedTask(t *testing.T, slots int) (*rig, *link.Session, wire.TaskStart, func()) {
	t.Helper()
	g := newRig(t)
	g.slots = slots
	s, stop := g.startFake()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		stop()
		t.Fatal(err)
	}
	return g, s, start, stop
}

func TestANamedBoxIsMadeCheckedOutAndSetUpInItsOwnPart(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	got, err := askNamed(g, s, start, "api", false)
	if err != nil || !got.Created || !got.Started || got.CheckedOut != "main at "+fakeCommit {
		t.Fatalf("starting Box api answered %+v, %v", got, err)
	}
	if st := partState(t, g, "t1", "box-api"); st != "running" {
		t.Fatalf("part box-api is %s, want running", st)
	}
	if st := partState(t, g, "t1", "box"); st != "not listed" {
		t.Fatalf("starting Box api made the main Box too: %s", st)
	}
	if last := g.host.upped[len(g.host.upped)-1]; last.Name != "api" || last.Fresh || last.NoBox {
		t.Fatalf("the last Up was %+v, want one that makes Box api", last)
	}
	if c := g.host.asked(); len(c) != 1 || c[0].Box != "api" {
		t.Fatalf("checkouts %+v, want one in Box api", c)
	}
	if ss := g.host.askedSetups(); len(ss) != 1 || ss[0].Box != "api" {
		t.Fatalf("setups %+v, want one in Box api", ss)
	}
}

func TestMainNamedOutLoudIsTheMainBox(t *testing.T) {
	g, s, start, stop := namedTask(t, 1)
	defer stop()
	if _, err := askNamed(g, s, start, "main", false); err != nil {
		t.Fatal(err)
	}
	if st := partState(t, g, "t1", "box"); st != "running" {
		t.Fatalf("part box is %s after starting Box main, want running", st)
	}
}

func TestAFreshBoxHasNoWarmStateAndNoSetup(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	start.Warm = &wire.WarmState{Key: "k", Image: "warm:k", Volume: "vol"}
	if _, err := askNamed(g, s, start, "scratch", true); err != nil {
		t.Fatal(err)
	}
	if _, err := askNamed(g, s, start, "scratch", true); err != nil {
		t.Fatalf("a repeat of a fresh start: %v", err)
	}
	last := g.host.upped[len(g.host.upped)-1]
	if last.Name != "scratch" || !last.Fresh || last.Warm != nil {
		t.Fatalf("Up made %+v, want a fresh Box scratch with no warm state", last)
	}
	if n := len(g.host.askedSetups()); n != 0 {
		t.Fatalf("%d setup lines ran in a fresh Box, want none", n)
	}
}

func TestABadBoxNameIsABadRequest(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	for _, name := range []string{"desk", "Web", "9lives", "a-name-that-is-far-too-long"} {
		if _, err := askNamed(g, s, start, name, false); !errors.Is(err, &wire.Error{Code: wire.CodeBadRequest}) {
			t.Errorf("starting Box %q answered %v, want bad_request", name, err)
		}
	}
	err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: "Web"}, nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeBadRequest}) {
		t.Errorf("stopping Box Web answered %v, want bad_request", err)
	}
}

func TestAnExtraBoxIsRefusedWhenTasksAndExtraBoxesFillTheSlots(t *testing.T) {
	g, s, start, stop := namedTask(t, 2)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatalf("the first extra Box of two slots: %v", err)
	}
	_, err := askNamed(g, s, start, "web", false)
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeRefused || !strings.Contains(we.Msg, "no free slot for Box web") {
		t.Fatalf("a second extra Box answered %v, want refused with a reason naming the slots", err)
	}
	if st := partState(t, g, "t1", "box-web"); st != "not listed" {
		t.Fatalf("the refused Box was made: %s", st)
	}
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatalf("a repeat start of the running Box api was refused: %v", err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: "api"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatalf("a stopped Box still held its slot: %v", err)
	}
	err = call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Name: "api"}, nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("waking a stopped Box with no slot free answered %v, want refused", err)
	}
}

func TestOneSlotRefusesAnyExtraBoxButNotTheMainBox(t *testing.T) {
	g, s, start, stop := namedTask(t, 1)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("an extra Box on one slot answered %v, want refused", err)
	}
	if _, err := askNamed(g, s, start, "", false); err != nil {
		t.Fatalf("the main Box on one slot: %v", err)
	}
}

func TestStoppingOneBoxLeavesTheOthersAndAnEmptyNameStopsEvery(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	for _, name := range []string{"", "api", "web"} {
		if _, err := askNamed(g, s, start, name, false); err != nil {
			t.Fatal(err)
		}
	}
	stopNamed := func(name string) {
		t.Helper()
		if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: name}, nil); err != nil {
			t.Fatalf("box.stop %q: %v", name, err)
		}
	}
	states := func() string {
		return strings.Join([]string{partState(t, g, "t1", "box"), partState(t, g, "t1", "box-api"), partState(t, g, "t1", "box-web"), partState(t, g, "t1", "desk")}, " ")
	}
	stopNamed("api")
	if got := states(); got != "running exited running running" {
		t.Fatalf("after stopping api the Boxes are %q", got)
	}
	stopNamed("main")
	if got := states(); got != "exited exited running running" {
		t.Fatalf("after stopping main the Boxes are %q", got)
	}
	stopNamed("")
	if got := states(); got != "exited exited exited running" {
		t.Fatalf("after stopping every Box the parts are %q, want the desk still running", got)
	}
	stopNamed("nope")
}

func TestAStoppedNamedBoxStartsAgainAndAMissingOneIsRefused(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence, Name: "api"}, nil); err != nil {
		t.Fatal(err)
	}
	var got wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Name: "api"}, &got); err != nil || !got.Started {
		t.Fatalf("starting the stopped Box api answered %+v, %v", got, err)
	}
	if st := partState(t, g, "t1", "box-api"); st != "running" {
		t.Fatalf("Box api is %s, want running", st)
	}
	err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Name: "ghost"}, nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("starting a Box the host does not have answered %v, want refused", err)
	}
}

func TestAFailedSetupIsKeptPerBox(t *testing.T) {
	g, s, start, stop := namedTask(t, 4)
	defer stop()
	g.host.failSetup = "make: *** [setup] Error 1"
	for range 2 {
		got, err := askNamed(g, s, start, "api", false)
		if err != nil || !strings.Contains(got.SetupFailed, g.host.failSetup) {
			t.Fatalf("Box api answered %+v, %v, want the setup's reason", got, err)
		}
	}
	if n := len(g.host.askedSetups()); n != 1 {
		t.Fatalf("the setup line ran %d times for Box api, want once", n)
	}
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	if ss := g.host.askedSetups(); len(ss) != 2 || ss[1].Box != "web" {
		t.Fatalf("setups %+v, want Box web to run its own line", ss)
	}
}
