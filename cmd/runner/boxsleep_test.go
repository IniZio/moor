package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func sleepBoxes(t *testing.T, g *rig, s *link.Session, f wire.Fence, name string) wire.BoxSleepReply {
	t.Helper()
	var got wire.BoxSleepReply
	if err := call(g.ctx, s, wire.KindBoxSleep, wire.BoxSleep{Fence: f, Name: name}, &got); err != nil {
		t.Fatalf("box.sleep: %v", err)
	}
	return got
}

func startReply(t *testing.T, g *rig, s *link.Session, f wire.Fence, name string) wire.BoxStartReply {
	t.Helper()
	var got wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: f, Name: name}, &got); err != nil {
		t.Fatalf("box.start: %v", err)
	}
	return got
}

// The watcher's look at a sleeping Box fails as a paused container's exec does, and must not end its commands.
func TestASleepingBoxKeepsItsCommandsRunningAndWakesAsItWas(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	n := outlive(t, g, s, start, "make e2e")
	await(t, g.ctx, lines, "exec 1 running", execIs("web", n, wire.ExecRunning))

	got := sleepBoxes(t, g, s, start.Fence, "web")
	if want := []wire.BoxSlept{{Name: "web", Memory: fakeSlept.Memory, Swap: fakeSlept.Swap}}; !reflect.DeepEqual(got.Boxes, want) {
		t.Fatalf("the sleep answered %+v, want %+v", got.Boxes, want)
	}
	if st := partState(t, g, "t1", "box-web"); st != "paused" || !reflect.DeepEqual(g.host.slept(), []domain.BoxName{"web"}) {
		t.Fatalf("part box-web is %s after the host was asked to sleep %v, want paused after Box web alone", st, g.host.slept())
	}
	_, boxes := g.host.looks()
	noExecLine(t, lines, "a line for a command of a sleeping Box", anyExec)
	if _, after := g.host.looks(); after == boxes {
		t.Fatal("the watcher never looked at the sleeping Box, so the test saw nothing")
	}

	if woke := startReply(t, g, s, start.Fence, "web"); !woke.Woke || woke.Started {
		t.Fatalf("the start of a sleeping Box answered %+v, want woke and not started", woke)
	}
	if hosts := g.host.hostsWritten(); len(hosts) != 0 {
		t.Errorf("the wake wrote /etc/hosts %d times, want none", len(hosts))
	}
	g.host.endExec("web", n, 0, nil)
	await(t, g.ctx, lines, "exec 1 ended in the woken Box", execIs("web", n, wire.ExecEnded))
}

func TestABoxStartTellsRanStartedAndWoke(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 2, 1), nil); err != nil {
		t.Fatal(err)
	}
	f := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	if got := startReply(t, g, s, f, ""); got != (wire.BoxStartReply{}) {
		t.Fatalf("a start of a running Box answered %+v, want neither started nor woke", got)
	}
	stopBox(t, g, s, f)
	if got := startReply(t, g, s, f, ""); got != (wire.BoxStartReply{Started: true}) {
		t.Fatalf("a start of a stopped Box answered %+v, want started", got)
	}
	sleepBoxes(t, g, s, f, "")
	if got := boxState(t, g, "t1"); got != "paused" {
		t.Fatalf("after the sleep the Box is %s, want paused", got)
	}
	if got := startReply(t, g, s, f, ""); got != (wire.BoxStartReply{Woke: true}) {
		t.Fatalf("a start of a sleeping Box answered %+v, want woke", got)
	}
	if got := boxState(t, g, "t1"); got != "running" {
		t.Fatalf("after the wake the Box is %s, want running", got)
	}
	if got := startReply(t, g, s, f, ""); got != (wire.BoxStartReply{}) {
		t.Fatalf("a start of the woken Box answered %+v, want neither", got)
	}
}

func TestABoxSleepOfAnOlderLaunchOrAStoppedBoxChangesNothingAndASecondOneAnswersAgain(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 2, 1), nil); err != nil {
		t.Fatal(err)
	}
	f := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	if got := sleepBoxes(t, g, s, wire.Fence{Task: "t1", Run: 1, Gen: 1}, ""); len(got.Boxes) != 0 || boxState(t, g, "t1") != "running" {
		t.Fatalf("a sleep of an older launch answered %+v and left the Box %s", got.Boxes, boxState(t, g, "t1"))
	}
	if got := sleepBoxes(t, g, s, wire.Fence{Task: "nope", Run: 1}, ""); len(got.Boxes) != 0 {
		t.Fatalf("a sleep for a task the host does not have answered %+v", got.Boxes)
	}
	stopBox(t, g, s, f)
	if got := sleepBoxes(t, g, s, f, ""); len(got.Boxes) != 0 || boxState(t, g, "t1") != "exited" {
		t.Fatalf("a sleep of a stopped Box answered %+v and left it %s", got.Boxes, boxState(t, g, "t1"))
	}
	startBox(t, g, s, f)
	first := sleepBoxes(t, g, s, f, "")
	flips := g.host.boxFlips()
	if again := sleepBoxes(t, g, s, f, ""); !reflect.DeepEqual(again, first) || len(first.Boxes) != 1 || g.host.boxFlips() != flips {
		t.Fatalf("a second sleep answered %+v after %+v, with %d flips after %d, want the same and no change", again, first, g.host.boxFlips(), flips)
	}
}

func TestAnAsleepBoxRefusesAShellAScreenAndACommandWithWordsThatSayAReplyWakesIt(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatal(err)
	}
	sleepBoxes(t, g, s, start.Fence, "api")
	const want = "Box api is asleep. A reply in its thread wakes it"
	refused := map[string]error{
		"a shell":  call(g.ctx, s, wire.KindBoxShell, wire.BoxShell{Fence: start.Fence, Name: "api", Cols: 80, Rows: 24}, nil),
		"a screen": call(g.ctx, s, wire.KindBoxScreen, wire.BoxScreen{Fence: start.Fence, Name: "api"}, nil),
	}
	_, refused["a command"] = execIn(g, s, start, "api", "true")
	for what, err := range refused {
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeRefused || !strings.Contains(we.Msg, want) {
			t.Errorf("%s in a sleeping Box answered %v, want refused saying %q", what, err, want)
		}
	}
	if n := g.host.screens.count(); n != 0 {
		t.Errorf("the refused screen opened %d in the Box", n)
	}
	if n := len(g.host.execs); n != 0 {
		t.Errorf("the host started execs in %d Boxes, want none", n)
	}
}
