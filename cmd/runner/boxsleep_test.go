package main

import (
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestAnAsleepBoxRefusesAShellAScreenAndACommandWithWordsThatSayAMessageWakesIt(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "api", false); err != nil {
		t.Fatal(err)
	}
	sleepBoxes(t, g, s, start.Fence, "api")
	const want = "Box api is asleep. A message to its task wakes it"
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

// A sleep ends each ssh connection carried into the Box it puts to sleep, so the far end sees it closed at once, and
// leaves another Box's alone. Once the Box wakes, a new connection gets in.
func TestASleepEndsTheSSHConnectionsIntoItsBoxAloneAndOneAfterTheWakeGetsIn(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	for _, name := range []string{"web", "api"} {
		if _, err := askNamed(g, s, start, name, false); err != nil {
			t.Fatal(err)
		}
	}
	web, api := openSSH(t, g, s, start.Fence, "web"), openSSH(t, g, s, start.Fence, "api")
	sleepBoxes(t, g, s, start.Fence, "web")
	ended := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, web); ended <- err }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the ssh connection into Box web still ran 5s after it went to sleep")
	}
	carries(t, api, g.host.sshServer("api", 0), "Box api's ssh connection after Box web slept")
	if woke := startReply(t, g, s, start.Fence, "web"); !woke.Woke {
		t.Fatalf("the start of the asleep Box answered %+v, want woke", woke)
	}
	carries(t, openSSH(t, g, s, start.Fence, "web"), g.host.sshServer("web", 1), "a new ssh connection into the woken Box web")
}

func openSSH(t *testing.T, g *rig, s *link.Session, f wire.Fence, name string) *link.Stream {
	t.Helper()
	st, err := s.Open(g.ctx, wire.KindBoxSSH, wire.BoxSSH{Fence: f, Name: name, Key: testSSHKey}, nil)
	if err != nil {
		t.Fatalf("box.ssh into %s: %v", name, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

const testSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// carries fails unless bytes written to st reach the SSH server's end server.
func carries(t *testing.T, st io.Writer, server net.Conn, what string) {
	t.Helper()
	go func() { _, _ = st.Write([]byte("hi")) }()
	_ = server.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 2)
	if _, err := io.ReadFull(server, got); err != nil || string(got) != "hi" {
		t.Fatalf("%s carried %q, %v, want hi", what, got, err)
	}
}
