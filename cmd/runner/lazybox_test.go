package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// lazyStart is a start of a task that gets its Box only once a shell command asks for it.
func lazyStart(task string) wire.TaskStart {
	s := startMsg(task, 1, 1)
	s.LazyBox, s.Setup = true, "make setup"
	return s
}

func specOf(s wire.TaskStart) *wire.BoxSpec {
	return &wire.BoxSpec{Repo: s.Repo, Ref: s.Ref, Commit: s.Commit, Setup: s.Setup, Proxies: s.Proxies, BoxEnv: s.BoxEnv, Images: s.Images, Warm: s.Warm}
}

func askBox(g *rig, s *link.Session, start wire.TaskStart) (wire.BoxStartReply, error) {
	var got wire.BoxStartReply
	err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start)}, &got)
	return got, err
}

func TestALazyStartChecksOutBeforeTheBoxAndStartsTheSessionWithNoBox(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if got := boxState(t, g, "t1"); got != "not listed" {
		t.Fatalf("the Box is %s after a lazy start, want none", got)
	}
	readers := g.host.askedReaders()
	if len(readers) != 1 || readers[0].Reader.Fence != lazyStart("t1").Fence || readers[0].URL != "https://github.com/example-org/shop-web.git" {
		t.Fatalf("checkouts before the Box %+v, want one of the launch", readers)
	}
	if n := len(g.host.asked()) + len(g.host.askedSetups()); n != 0 {
		t.Fatalf("the start checked out or set up in a Box %d times, want none", n)
	}
	var got []string
	for _, l := range g.notesOn(t, s) {
		got = append(got, l.Text)
	}
	want := []string{
		domain.NoteText(domain.PhaseDesk, string(g.portal.Agent().Runner)), domain.NoteText(domain.PhaseCheckout, "main at "+fakeCommit),
		fakeFirstFill().Checked(fakeMirrorCheckout(), domain.DefaultGitCacheLimits()).Note(), domain.PhasePrompt,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("notes %q, want %q", got, want)
	}
}

func TestAFailedCheckoutBeforeTheBoxFailsTheStartWithGitsReason(t *testing.T) {
	g := newRig(t)
	g.host.failReader = "fatal: repository not found"
	s, stop := g.startFake()
	defer stop()
	err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil)
	if err == nil || !strings.Contains(err.Error(), g.host.failReader) {
		t.Fatalf("the start answered %v, want git's reason", err)
	}
	if n := len(g.desks.core("t1").Terminals()); n != 0 {
		t.Fatalf("%d sessions after a failed checkout", n)
	}
}

func TestTheFirstBoxStartMakesTheBoxChecksOutAndSetsUpAndARepeatFindsItDone(t *testing.T) {
	g := newRig(t)
	g.host.setupOut = "installed 41 packages"
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	first, err := askBox(g, s, start)
	if err != nil || !first.Created || !first.Started || first.CheckedOut != "main at "+fakeCommit || first.SetupFailed != "" {
		t.Fatalf("the first Box start answered %+v, %v", first, err)
	}
	if got := boxState(t, g, "t1"); got != "running" {
		t.Fatalf("the Box is %s, want running", got)
	}
	await(t, g.ctx, lines, "the Box line", partIs("t1", "box", "running"))
	await(t, g.ctx, lines, "the setup note", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")))
	again, err := askBox(g, s, start)
	if err != nil || again.Created || again.Started || again.CheckedOut != first.CheckedOut {
		t.Fatalf("a second Box start answered %+v, %v, want the running Box as it is", again, err)
	}
	if g.host.madeBoxes() != 1 || g.host.ranSetups() != 1 {
		t.Fatalf("%d Boxes made and %d setups run, want one of each", g.host.madeBoxes(), g.host.ranSetups())
	}
}

func TestTwoBoxStartsAtOnceMakeOneBoxAndRunSetupOnce(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	replies := make(chan wire.BoxStartReply, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			got, err := askBox(g, s, start)
			replies <- got
			errs <- err
		}()
	}
	<-g.host.setupBegun
	close(g.host.setupGate)
	created := 0
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if (<-replies).Created {
			created++
		}
	}
	if created != 1 || g.host.madeBoxes() != 1 || g.host.ranSetups() != 1 {
		t.Fatalf("%d replies said created, %d Boxes made, %d setups run: want one of each", created, g.host.madeBoxes(), g.host.ranSetups())
	}
}

func TestAFailedSetupLeavesTheBoxUpAnswersTheReasonAndIsNotRunAgain(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "make: *** [setup] Error 1"
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		got, err := askBox(g, s, start)
		if err != nil || !strings.Contains(got.SetupFailed, g.host.failSetup) {
			t.Fatalf("Box start %d answered %+v, %v, want the setup's reason", i, got, err)
		}
	}
	if got := boxState(t, g, "t1"); got != "running" {
		t.Fatalf("the Box is %s after its setup failed, want running", got)
	}
	if n := len(g.host.askedSetups()); n != 1 {
		t.Fatalf("the setup line ran %d times, want once for the launch", n)
	}
}

func TestAStopDuringABoxStartCutsItShortAndRemovesTheTask(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 1)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() {
		_, err := askBox(g, s, start)
		started <- err
	}()
	<-g.host.setupBegun
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatalf("the stop: %v", err)
	}
	if err := <-started; !errors.Is(err, &wire.Error{Code: wire.CodeCancelled}) {
		t.Fatalf("the Box start a stop cut short answered %v, want cancelled", err)
	}
	if held, _ := g.host.List(g.ctx); len(held) != 0 {
		t.Fatalf("after the stop the host holds %+v", held)
	}
}

func TestABoxStartSentAgainAfterARunnerRestartCarriesOn(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	s, stop := g.startFake()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	cut := make(chan error, 1)
	go func() {
		_, err := askBox(g, s, start)
		cut <- err
	}()
	<-g.host.setupBegun
	stop()
	if err := <-cut; err == nil {
		t.Fatal("a Box start cut by the runner's end answered as done")
	}
	close(g.host.setupGate)

	s, stop = g.startFake()
	defer stop()
	got, err := askBox(g, s, start)
	if err != nil || got.Created || got.CheckedOut == "" {
		t.Fatalf("the Box start sent again answered %+v, %v, want the Box made before kept", got, err)
	}
	if g.host.madeBoxes() != 1 || g.host.ranSetups() != 1 {
		t.Fatalf("%d Boxes made and %d setups run, want one of each", g.host.madeBoxes(), g.host.ranSetups())
	}
}

func TestABoxStartForALaunchTheHostDoesNotRunIsRefused(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if _, err := askBox(g, s, start); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("a Box start for a task the host does not have answered %v, want refused", err)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	older := start
	older.Run = 0
	if _, err := askBox(g, s, older); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("a Box start for an older launch answered %v, want refused", err)
	}
	if g.host.madeBoxes() != 0 {
		t.Fatalf("a refused Box start made %d Boxes", g.host.madeBoxes())
	}
}

func TestTheRunnerSpeaksTheLazyBoxProtocol(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Proto < wire.ProtoLazyBox {
		t.Fatalf("status %+v, %v, want a protocol that serves a Box start with a spec", st, err)
	}
}

func TestAFailedSetupLineEndsItsStepWithANoteOfItsReason(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "make: *** [setup] Error 1"
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	if _, err := askBox(g, s, start); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the setup failed note", noteIs("t1", domain.NoteText(domain.PhaseSetupFailed, "make setup\n"+g.host.failSetup)))
}

func TestAStartFromAPortalBeforeLazyBoxesMakesTheBoxAndSetsItUpBeforeTheSession(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	old := startMsg("t1", 1, 1)
	old.Setup = "make setup"
	if b, _ := json.Marshal(old); strings.Contains(string(b), "lazy_box") {
		t.Fatalf("the start %s is not one an older portal sends", b)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, old, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if got := boxState(t, g, "t1"); got != "running" || g.host.madeBoxes() != 1 || g.host.ranSetups() != 1 || len(g.host.askedReaders()) != 0 {
		t.Fatalf("the Box is %s, %d made, %d setups, %d reader checkouts; want one Box set up with the task", got, g.host.madeBoxes(), g.host.ranSetups(), len(g.host.askedReaders()))
	}
}
