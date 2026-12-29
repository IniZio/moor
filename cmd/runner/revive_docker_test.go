package main

import (
	"context"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// stopEvery stops each container of the prefix as a reboot does.
func stopEvery(t *testing.T, prefix string) {
	t.Helper()
	ids := running(t, prefix)
	if out, err := exec.Command("docker", append([]string{"stop"}, ids...)...).CombinedOutput(); err != nil {
		t.Fatalf("docker stop: %v: %s", err, out)
	}
}

func inDesk(t *testing.T, prefix, script string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", prefix+"-t1-desk", "sh", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s in the desk: %v: %s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A task whose every container was stopped, as a reboot leaves it, runs the same containers again after a revive, its
// desk's own files kept, and its harness resumes the session it declares. No line tells the session finished from the
// revive on until it is live again.
func TestARevivedTaskRunsItsOwnContainersAgainAndItsHarnessResumesItsSession(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, h.start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	before := running(t, prefix)
	id := inDesk(t, prefix, "cat /share/standin/session; echo kept > \"$HOME/revive-marker\"")
	stopEvery(t, prefix)
	if n := len(running(t, prefix)); n != 0 {
		t.Fatalf("%d containers still run after the stop", n)
	}
	time.Sleep(2 * time.Second)
	for len(lines) > 0 {
		if l := <-lines; l.Part == runner.SessionPart {
			t.Logf("as the desk stopped the watch told %s %d", l.State, l.Code)
		}
	}
	revive := h.start
	revive.Revive = true
	if err := call(g.ctx, s, wire.KindTaskStart, revive, nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	liveWithNoFinished(t, g.ctx, lines)
	if after := running(t, prefix); !slices.Equal(without(before, containerID(t, prefix+"-t1-box")), after) {
		t.Fatalf("the revive ran other containers: %v, then %v", before, after)
	}
	if got := inDesk(t, prefix, "cat \"$HOME/revive-marker\""); got != "kept" {
		t.Fatalf("the desk's own file after the revive: %q, want kept", got)
	}
	if got := inDesk(t, prefix, "cat /desk/resumed.log"); got != "resumed "+id {
		t.Fatalf("the revived harness logged %q, want it resumed session %s", got, id)
	}
}

// A desk that starts again keeps its herdr-core's terminals, so the session's shows finished until the revive starts a
// new one. Held open between the two, the watch tells no finished session.
func TestARevivedDeskTellsNoFinishedSessionBeforeTheReviveStartsIt(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	held := gateRevive(h)
	s, stop := g.start(held, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, h.start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	stopEvery(t, prefix)
	revive := h.start
	revive.Revive = true
	done := make(chan error, 1)
	go func() { done <- call(g.ctx, s, wire.KindTaskStart, revive, nil) }()
	<-held.begun
	t.Logf("the started desk's herdr-core holds: %s", inDesk(t, prefix, "hc ls --json"))
	noFinishedFor(t, lines, 8*time.Second)
	close(held.gate)
	if err := <-done; err != nil {
		t.Fatalf("revive: %v", err)
	}
	liveWithNoFinished(t, g.ctx, lines)
}

// The agent's next Box command starts a stopped Box, so a revive leaves a stopped one stopped and fails on no gone one.
func TestAReviveLeavesTheBoxStoppedOrGoneAndRunsTheRest(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, h.start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	revive := h.start
	revive.Revive = true
	stopEvery(t, prefix)
	if err := call(g.ctx, s, wire.KindTaskStart, revive, nil); err != nil {
		t.Fatalf("revive with the Box stopped: %v", err)
	}
	want := map[string]string{"box": "exited", "boxproxy": "running", "relay": "running", "deskproxy": "running", "desk": "running"}
	if got := partStates(t, prefix); !maps.Equal(got, want) {
		t.Fatalf("after a revive with the Box stopped the parts are %v, want %v", got, want)
	}
	if out, err := exec.Command("docker", "rm", prefix+"-t1-box").CombinedOutput(); err != nil {
		t.Fatalf("docker rm the Box: %v: %s", err, out)
	}
	stopEvery(t, prefix)
	if err := call(g.ctx, s, wire.KindTaskStart, revive, nil); err != nil {
		t.Fatalf("revive with the Box gone: %v", err)
	}
	delete(want, "box")
	if got := partStates(t, prefix); !maps.Equal(got, want) {
		t.Fatalf("after a revive with the Box gone the parts are %v, want %v", got, want)
	}
}

func partStates(t *testing.T, prefix string) map[string]string {
	t.Helper()
	out := map[string]string{}
	b, err := exec.Command("docker", "ps", "-a", "--filter", "label=moor.product="+prefix, "--format", "{{.Names}} {{.State}}").Output()
	if err != nil {
		t.Fatalf("docker ps: %v", err)
	}
	for _, l := range strings.Fields(strings.ReplaceAll(string(b), " ", "=")) {
		name, state, _ := strings.Cut(l, "=")
		out[strings.TrimPrefix(name, prefix+"-t1-")] = state
	}
	return out
}

func containerID(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("docker", "inspect", "-f", "{{.Id}}", name).Output()
	if err != nil {
		t.Fatalf("docker inspect %s: %v", name, err)
	}
	return strings.TrimSpace(string(out))
}

func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
}

// liveWithNoFinished reads session lines until one tells the session live, failing the test on a finished one first.
func liveWithNoFinished(t *testing.T, ctx context.Context, lines <-chan wire.TaskWatchLine) {
	t.Helper()
	for {
		l := await(t, ctx, lines, "the revived session live", func(l wire.TaskWatchLine) bool { return l.Part == runner.SessionPart })
		if l.State == wire.SessionFinished {
			t.Fatalf("after the revive the watch told the session finished, code %d", l.Code)
		}
		if l.State == wire.SessionLive {
			return
		}
	}
}
