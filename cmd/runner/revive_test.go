package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/adapter/herdr/herdrtest"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// revive starts each part of the launch's that exited, as Docker does, and fails naming each part it has no container
// for, starting none. With NoBox the Box is left as it is.
func (h *fakeHost) revive(held runner.Held, b runner.Box) error {
	want := partNames
	if b.NoBox {
		want = deskPartNames
	}
	if !slices.ContainsFunc(held.Parts, func(x runner.Part) bool { return x.Name == "boxproxy" }) {
		want = inPartNames
	}
	var gone []string
	for _, p := range want {
		if !slices.ContainsFunc(held.Parts, func(x runner.Part) bool { return x.Name == p }) {
			gone = append(gone, "the "+p+" container is gone")
		}
	}
	if len(gone) > 0 {
		return errors.New(strings.Join(gone, ", "))
	}
	held.Parts = slices.Clone(held.Parts)
	for i, p := range held.Parts {
		if slices.Contains(want, p.Name) {
			held.Parts[i].State = "running"
		}
	}
	h.tasks[held.Fence.Task] = held
	if h.deskStarted != nil {
		h.deskStarted(held.Fence.Task)
	}
	return nil
}

// reboot leaves every part of task exited, as a host reboot does. Its desk answers nothing until a revive starts it,
// then runs a herdr-core that kept the session's terminal, finished, as hc does.
func (g *rig) reboot(t *testing.T, task string) {
	t.Helper()
	g.host.mu.Lock()
	held := g.host.tasks[task]
	held.Parts = slices.Clone(held.Parts)
	for i := range held.Parts {
		held.Parts[i].State = "exited"
	}
	g.host.tasks[task] = held
	g.host.deskStarted = g.desks.start
	g.host.mu.Unlock()
	old := g.desks.core(task)
	kept := herdrtest.New()
	for _, term := range old.Terminals() {
		c := herdr.Dial(kept.Connect())
		if err := c.Hello(g.ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Run(g.ctx, herdr.RunReq{Argv: []string{"harness"}, Name: *term.Name, Labels: term.Labels}); err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		kept.Exit(*term.Name, -1)
	}
	g.desks.mu.Lock()
	if g.desks.stopped == nil {
		g.desks.stopped = map[string]*herdrtest.Core{}
	}
	g.desks.stopped[task] = kept
	g.desks.mu.Unlock()
	old.Stop()
}

func (d *desks) start(task string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.stopped[task]; c != nil {
		d.cores[task] = c
		delete(d.stopped, task)
	}
}

func revived(s wire.TaskStart) wire.TaskStart {
	s.Revive = true
	return s
}

func (g *rig) partStates(t *testing.T, task string) []string {
	t.Helper()
	held, err := g.host.List(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range held {
		for _, p := range h.Parts {
			if h.Fence.Task == task {
				out = append(out, p.Name+" "+p.State)
			}
		}
	}
	slices.Sort(out)
	return out
}

func allRunning(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n + " running"
	}
	slices.Sort(out)
	return out
}

func deskRunningBoxExited() []string {
	return slices.Sorted(slices.Values(append(allRunning(deskPartNames), "box exited")))
}

// typedAndListed starts a typed task, lists its first launch's tools and waits for its prompt.
func typedAndListed(t *testing.T, g *rig, s *link.Session, start wire.TaskStart) <-chan wire.TaskWatchLine {
	t.Helper()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	return lines
}

// A revive after a reboot starts the parts again and the session in the desk, and nothing of a start's first steps:
// no resume counted, no saved session put back, no checkout, and no line typed to the launch that resumes the agent.
func TestAReviveStartsTheExitedPartsAndTheSessionAndRunsNoStepOfAFirstStart(t *testing.T) {
	g := newRig(t)
	g.promptWait = 50 * time.Millisecond
	start := typedStart("t1", 1, "fix the build")
	s, stop := g.startFake()
	typedAndListed(t, g, s, start)
	checkouts := len(g.host.asked())
	stop()
	g.reboot(t, "t1")

	s, stop = g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	rv := revived(start)
	rv.Session = &wire.SessionRestore{Files: []wire.SessionGet{{Path: "projects/x.jsonl", Size: 1, URL: "http://127.0.0.1:1/x"}}}
	if err := call(g.ctx, s, wire.KindTaskStart, rv, nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	if got, want := g.partStates(t, "t1"), deskRunningBoxExited(); !slices.Equal(got, want) {
		t.Fatalf("after the revive the parts are %q, want %q", got, want)
	}
	if n := len(g.host.asked()); n != checkouts {
		t.Errorf("the revive asked for %d checkouts, want none", n-checkouts)
	}
	g.host.mu.Lock()
	resumes := g.host.resumes["t1"]
	g.host.mu.Unlock()
	if resumes != 0 {
		t.Errorf("the revive counted %d resumed starts, want none", resumes)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * g.promptWait)
	if sent := g.desks.core("t1").Sent(sessionName); len(sent) != 0 {
		t.Errorf("the revived launch was typed %q, want nothing: its agent resumes its own session", sent)
	}
	for _, n := range g.notesOn(t, s) {
		t.Errorf("the revive noted %q, want no note", n.Text)
	}
}

// A harness that takes its prompt at launch is given none when it is revived: it would start the task over.
func TestARevivedHarnessIsGivenNoPromptAtLaunch(t *testing.T) {
	if env := sessionEnv(revived(startMsg("t1", 1, 1))); env["TASK_PROMPT"] != "" {
		t.Fatalf("a revived launch gets TASK_PROMPT %q, want none", env["TASK_PROMPT"])
	}
}

func TestAReviveSentTwiceStartsOneSession(t *testing.T) {
	g := newRig(t)
	g.promptWait = 50 * time.Millisecond
	start := typedStart("t1", 1, "fix the build")
	s, stop := g.startFake()
	defer stop()
	lines := typedAndListed(t, g, s, start)
	g.reboot(t, "t1")
	for range 2 {
		if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
			t.Fatalf("revive: %v", err)
		}
	}
	await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	if n := liveSessions(core); n != 1 {
		t.Fatalf("two revives left %d live sessions in the desk, want one", n)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * g.promptWait)
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Errorf("the revived launch was typed %q, want nothing", sent)
	}
	if got, want := g.partStates(t, "t1"), deskRunningBoxExited(); !slices.Equal(got, want) {
		t.Fatalf("after two revives the parts are %q, want %q", got, want)
	}
}

func TestAReviveOfATaskThatRunsChangesNothing(t *testing.T) {
	g := newRig(t)
	g.promptWait = 50 * time.Millisecond
	start := typedStart("t1", 1, "fix the build")
	s, stop := g.startFake()
	defer stop()
	typedAndListed(t, g, s, start)
	core := g.desks.core("t1")
	g.desks.core("t1").SetStatus(sessionName, wire.SessionWorking, "")
	before, ups := core.Sent(sessionName), g.host.ups
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	time.Sleep(10 * g.promptWait)
	if n := len(core.Terminals()); n != 1 {
		t.Fatalf("a revive of a running task left %d sessions, want the one it had", n)
	}
	if sent := core.Sent(sessionName); !slices.Equal(sent, before) {
		t.Errorf("a revive of a running task typed %q after %q, want nothing more", sent[len(before):], before)
	}
	if g.host.ups != ups || !slices.Equal(g.partStates(t, "t1"), allRunning(partNames)) {
		t.Errorf("a revive of a running task changed its parts: %d ups, then %d, parts %q", ups, g.host.ups, g.partStates(t, "t1"))
	}
	if levels := g.sessionLevels(t, s); len(levels) != 1 || levels[0].State != wire.SessionWorking {
		t.Errorf("after a revive of a working session a new watch tells %+v, want it working", levels)
	}
}

// sessionLevels are the session lines among the first levels of a new watch.
func (g *rig) sessionLevels(t *testing.T, s *link.Session) []wire.TaskWatchLine {
	t.Helper()
	ctx, cancel := context.WithTimeout(g.ctx, 500*time.Millisecond)
	defer cancel()
	lines := watch(t, ctx, s)
	var out []wire.TaskWatchLine
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				return out
			}
			if l.Part == runner.SessionPart {
				out = append(out, l)
			}
		case <-ctx.Done():
			return out
		}
	}
}

func TestAReviveWithAPartGoneFailsNamingItAndRemovesNothing(t *testing.T) {
	g := newRig(t)
	start := startMsg("t1", 1, 1)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.reboot(t, "t1")
	g.host.mu.Lock()
	held := g.host.tasks["t1"]
	held.Parts = slices.DeleteFunc(slices.Clone(held.Parts), func(p runner.Part) bool { return p.Name == "relay" })
	g.host.tasks["t1"] = held
	g.host.mu.Unlock()
	left := g.partStates(t, "t1")
	for range 2 {
		err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil)
		var we *wire.Error
		if !errors.As(err, &we) || we.Code == wire.CodeCancelled || !strings.Contains(we.Msg, "the relay container is gone") {
			t.Fatalf("a revive with the relay gone: %v, want a failure naming it", err)
		}
	}
	if got := g.partStates(t, "t1"); !slices.Equal(got, left) {
		t.Errorf("the failed revive changed the parts from %q to %q", left, got)
	}
	if slices.Contains(g.host.events, "down") {
		t.Error("the failed revive took the task down")
	}
	g.desks.mu.Lock()
	kept := g.desks.stopped["t1"]
	g.desks.mu.Unlock()
	if kept == nil || liveSessions(kept) != 0 {
		t.Error("the failed revive started the desk or a session in it")
	}
}

// A revived session counts its turns from nothing, so the runner numbers them on after the ones it told, which the
// portal would otherwise take for turns it had heard.
func TestARevivedSessionsTurnsNumberOnAfterTheTurnsBeforeIt(t *testing.T) {
	g := newRig(t)
	start := startMsg("t1", 1, 1)
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	for range 2 {
		g.desks.core("t1").SetStatus(sessionName, wire.SessionWorking, "")
		await(t, g.ctx, lines, "the agent working", sessionIs("t1", wire.SessionWorking))
		g.desks.core("t1").SetStatus(sessionName, wire.SessionDone, "")
		await(t, g.ctx, lines, "the turn ended", sessionIs("t1", wire.SessionDone))
	}
	stop()
	g.reboot(t, "t1")

	s, stop = g.startFake()
	defer stop()
	lines = watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	g.desks.core("t1").SetStatus(sessionName, wire.SessionWorking, "")
	if l := await(t, g.ctx, lines, "the revived agent working", sessionIs("t1", wire.SessionWorking)); l.Turn != 2 {
		t.Errorf("the revived agent works after turn %d, want after the 2 told before", l.Turn)
	}
	g.desks.core("t1").SetStatus(sessionName, wire.SessionDone, "")
	if l := await(t, g.ctx, lines, "the revived turn ended", sessionIs("t1", wire.SessionDone)); l.Turn != 3 {
		t.Errorf("the revived agent's first turn is told as %d, want 3", l.Turn)
	}
}

// gatedRevive holds each revive once its parts run again, before the session is started in the desk.
type gatedRevive struct {
	runner.Host
	begun, gate chan struct{}
}

func gateRevive(h runner.Host) gatedRevive {
	return gatedRevive{Host: h, begun: make(chan struct{}), gate: make(chan struct{})}
}

func (h gatedRevive) Up(ctx context.Context, b runner.Box) error {
	if err := h.Host.Up(ctx, b); err != nil {
		return fmt.Errorf("gated up: %w", err)
	}
	if b.Revive {
		h.begun <- struct{}{}
		select {
		case <-h.gate:
		case <-ctx.Done():
		}
	}
	return nil
}

// The harness ended as its desk stopped, and the runner ran on. Once the desk runs again and holds no session yet, no
// watch tells the session finished, an edge or a level, until the revive starts it.
func TestAWatchTellsNoFinishedSessionBetweenARevivedDesksStartAndItsSessions(t *testing.T) {
	g := newRig(t)
	h := gateRevive(g.host)
	s, stop := g.start(h, g.desks.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	start := startMsg("t1", 1, 1)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.desks.core("t1").Exit(sessionName, 143)
	await(t, g.ctx, lines, "the session ended with its desk", sessionIs("t1", wire.SessionFinished))
	g.reboot(t, "t1")
	done := make(chan error, 1)
	go func() { done <- call(g.ctx, s, wire.KindTaskStart, revived(start), nil) }()
	<-h.begun
	noFinishedFor(t, lines, time.Second)
	for _, l := range g.sessionLevels(t, s) {
		t.Errorf("between the desk's start and the session's a new watch tells %+v, want no session", l)
	}
	close(h.gate)
	if err := <-done; err != nil {
		t.Fatalf("revive: %v", err)
	}
	for {
		l := await(t, g.ctx, lines, "the session live again", func(l wire.TaskWatchLine) bool { return l.Part == runner.SessionPart })
		if l.State == wire.SessionFinished {
			t.Fatalf("the watch told the session finished before it was started again")
		}
		if l.State == "live" {
			return
		}
	}
}

func TestTheRunnerSpeaksTheReviveProtocol(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Proto < wire.ProtoRevive {
		t.Fatalf("status %+v, %v, want a protocol that reads a revive", st, err)
	}
}

// noFinishedFor fails the test if a line tells a session finished within d.
func noFinishedFor(t *testing.T, lines <-chan wire.TaskWatchLine, d time.Duration) {
	t.Helper()
	end := time.After(d)
	for {
		select {
		case l := <-lines:
			if l.Part == runner.SessionPart && l.State == wire.SessionFinished {
				t.Fatalf("the watch told the session finished, code %d, before the revive started it", l.Code)
			}
		case <-end:
			return
		}
	}
}

func liveSessions(c *herdrtest.Core) int {
	n := 0
	for _, term := range c.Terminals() {
		if term.Live() {
			n++
		}
	}
	return n
}
