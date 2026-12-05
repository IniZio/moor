package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// prefetchStart is a start that brings the agent up at once, with the repositories of repos beside it.
func prefetchStart(task string, repos ...string) wire.TaskStart {
	s := startMsg(task, 1, 1)
	s.LazyBox, s.Prefetch, s.Repo = true, true, wire.Repo{}
	s.Repos = []wire.RepoStart{}
	for _, p := range repos {
		s.Repos = append(s.Repos, wire.RepoStart{Repo: wire.Repo{Host: "github.com", Path: p}})
	}
	return s
}

func TestAPrefetchStartPlacesEachRepositorysFilesAndStartsTheSessionBeforeAnyCheckout(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	terminalsAtCheckout := make(chan int, 2)
	g.host.onReader = func(runner.Checkout) { terminalsAtCheckout <- len(g.desks.core("t1").Terminals()) }
	s, stop := g.startFake()
	defer stop()
	var got wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, prefetchStart("t1", "example-org/shop-web", "oursky/handbook"), &got); err != nil {
		t.Fatal(err)
	}
	places := g.host.placed()
	if len(places) != 2 || places[0].Dir != "shop-web" || places[1].Dir != "handbook" || strings.Join(places[0].Files, " ") != "CLAUDE.md AGENTS.md" {
		t.Fatalf("placed %+v, want CLAUDE.md and AGENTS.md of each repository in its own directory", places)
	}
	if got.Prefetched == nil || len(got.Prefetched.Commits) != 2 || got.Prefetched.Commits[0].Commit != fakeHead || got.Prefetched.Commits[1].Repo.Path != "oursky/handbook" {
		t.Fatalf("the start answered %+v, want each repository's placed commit", got.Prefetched)
	}
	for range 2 {
		if n := <-terminalsAtCheckout; n != 1 {
			t.Fatalf("a checkout began with %d sessions, want the session started first", n)
		}
	}
	close(g.host.readerGate)
	lines := watch(t, g.ctx, s)
	await(t, g.ctx, lines, "the handbook checked out", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "handbook: main at "+fakeCommit)))
	if n := len(g.host.asked()) + g.host.madeBoxes(); n != 0 {
		t.Fatalf("a prefetch start made or checked out a Box %d times, want none", n)
	}
}

func TestABoxStartJoinsTheCheckoutInFlightAndChecksOutNothingItself(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	start := prefetchStart("t1", "example-org/shop-web")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	spec := &wire.BoxSpec{Repo: start.Repos[0].Repo, Dir: "shop-web", Setup: "make setup", Proxies: start.Proxies}
	replies := make(chan wire.BoxStartReply, 1)
	errs := make(chan error, 1)
	go func() {
		var got wire.BoxStartReply
		errs <- call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: spec}, &got)
		replies <- got
	}()
	await(t, g.ctx, lines, "the Box up and waiting on the checkout", noteIs("t1", domain.PhaseBox))
	select {
	case err := <-errs:
		t.Fatalf("the Box start answered %v with the checkout still held", err)
	default:
	}
	close(g.host.readerGate)
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if got := <-replies; got.CheckedOut != "main at "+fakeCommit || !got.Created {
		t.Fatalf("the Box start answered %+v, want the flight's checkout", got)
	}
	if n := len(g.host.asked()); n != 0 {
		t.Fatalf("the Box checked out %d times beside the flight, want none", n)
	}
	if setups := g.host.askedSetups(); len(setups) != 1 || setups[0].Dir != "shop-web" {
		t.Fatalf("setups %+v, want one in the repository's directory", setups)
	}
}

func TestABoxStartAfterARestartChecksOutInTheDirectoryItsSpecNames(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	start := prefetchStart("t1", "example-org/shop-web")
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the checkout", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "shop-web: main at "+fakeCommit)))
	stop()
	s, stop = g.startFake()
	defer stop()
	spec := &wire.BoxSpec{Repo: start.Repos[0].Repo, Dir: "shop-web", Setup: "make setup", Proxies: start.Proxies}
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: spec}, nil); err != nil {
		t.Fatal(err)
	}
	asked, setups := g.host.asked(), g.host.askedSetups()
	if len(asked) != 1 || asked[0].Dir != "shop-web" || len(setups) != 1 || setups[0].Dir != "shop-web" {
		t.Fatalf("after a restart the Box checked out %+v and set up %+v, want both in shop-web", asked, setups)
	}
}

func TestASecondRepositoryOfTheSameNameIsRefusedWithANoteAskingForAName(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	var got wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, prefetchStart("t1", "org-a/app", "org-b/app"), &got); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the refusal", noteIs("t1", domain.NoteText(domain.PhaseCheckoutFailed, "app: github.com/org-b/app has the name of github.com/org-a/app, so it needs a name of its own")))
	await(t, g.ctx, lines, "org-a/app checked out", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "app: main at "+fakeCommit)))
	if places, readers := g.host.placed(), g.host.askedReaders(); len(places) != 1 || places[0].Repo.Path != "org-a/app" || len(readers) != 1 || !strings.Contains(readers[0].URL, "org-a/app") {
		t.Fatalf("placed %+v and checked out %+v, want org-a/app alone in app", places, readers)
	}
	if c := got.Prefetched.Commits; len(c) != 2 || c[0].Commit != fakeHead || c[1].Repo.Path != "org-b/app" || c[1].Commit != "" {
		t.Fatalf("the start answered %+v, want no commit for org-b/app", c)
	}
}

func TestARepeatedStartLeavesTheRunningCheckoutAlone(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	began := make(chan runner.Checkout, 2)
	g.host.onReader = func(c runner.Checkout) { began <- c }
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	start := prefetchStart("t1", "example-org/shop-web")
	var first, again wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, start, &first); err != nil {
		t.Fatal(err)
	}
	<-began
	if err := call(g.ctx, s, wire.KindTaskStart, start, &again); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(g.host.order(), " "); got != "place shop-web" {
		t.Fatalf("the host saw %q after a repeated start, want one placement and its checkout still running", got)
	}
	if again.Prefetched == nil || again.Prefetched.Commits[0].Commit != fakeHead {
		t.Fatalf("the repeated start answered %+v, want the placed commit again", again.Prefetched)
	}
	close(g.host.readerGate)
	await(t, g.ctx, lines, "the checkout", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "shop-web: main at "+fakeCommit)))
	stop()
	if n := len(began); n != 0 {
		t.Fatalf("a repeated start began %d more checkouts, want none", n)
	}
}

func TestANewerStartLandsTheOlderLaunchsCheckoutBeforeItsOwn(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	older := prefetchStart("t1", "example-org/shop-web")
	if err := call(g.ctx, s, wire.KindTaskStart, older, nil); err != nil {
		t.Fatal(err)
	}
	newer := prefetchStart("t1", "example-org/shop-web")
	newer.Run = 2
	if err := call(g.ctx, s, wire.KindTaskStart, newer, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(g.host.order(), " "); got != "place shop-web reader-ended place shop-web" {
		t.Fatalf("the host saw %q, want the older checkout ended before the newer launch placed", got)
	}
	lines := watch(t, g.ctx, s)
	close(g.host.readerGate)
	await(t, g.ctx, lines, "the newer checkout", func(l wire.TaskWatchLine) bool {
		return l.Fence == newer.Fence && l.Text == domain.NoteText(domain.PhaseCheckout, "shop-web: main at "+fakeCommit)
	})
}

func TestAStopDuringABackgroundCheckoutEndsItBeforeTheTaskGoesDown(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	start := prefetchStart("t1", "example-org/shop-web")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(g.host.order(), " "); got != "place shop-web reader-ended down" {
		t.Fatalf("the host saw %q, want the checkout ended before the task went down", got)
	}
	if got := boxState(t, g, "t1"); got != "not listed" {
		t.Fatalf("the task is %s after a stop", got)
	}
}

func TestAFailedBackgroundCheckoutIsANoteAndTheStartStillAnswers(t *testing.T) {
	g := newRig(t)
	g.host.failReader = "fatal: repository not found"
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, prefetchStart("t1", "example-org/shop-web"), nil); err != nil {
		t.Fatalf("the start failed on a background checkout: %v", err)
	}
	await(t, g.ctx, lines, "the failure note", noteIs("t1", domain.NoteText(domain.PhaseCheckoutFailed, "shop-web: fatal: repository not found")))
}

func TestAnEmptyListStartsTheAgentAndABoxWithNoTree(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	var got wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: &wire.BoxSpec{Setup: "make setup", Proxies: start.Proxies}}, &got); err != nil || !got.Created || got.CheckedOut != "" {
		t.Fatalf("the Box start answered %+v, %v, want a Box with no tree", got, err)
	}
	if n := len(g.host.askedReaders()) + len(g.host.asked()) + len(g.host.askedSetups()) + len(g.host.placed()); n != 0 {
		t.Fatalf("an empty list checked out, placed or set up %d times, want none", n)
	}
}

func TestAFailedMirrorFillChecksTheRepositoryOutBeforeTheSessionAndAnswersItsCommit(t *testing.T) {
	g := newRig(t)
	g.host.failFill = "no space left on the mirror disk"
	terminalsAtCheckout := make(chan int, 1)
	g.host.onReader = func(runner.Checkout) { terminalsAtCheckout <- len(g.desks.core("t1").Terminals()) }
	s, stop := g.startFake()
	defer stop()
	var got wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, prefetchStart("t1", "example-org/shop-web"), &got); err != nil {
		t.Fatal(err)
	}
	if n := <-terminalsAtCheckout; n != 0 {
		t.Fatalf("the checkout began with %d sessions, want it before the session", n)
	}
	if got.Prefetched == nil || len(got.Prefetched.Commits) != 1 || got.Prefetched.Commits[0].Commit != fakeHead {
		t.Fatalf("the start answered %+v, want the checked-out commit", got.Prefetched)
	}
	if n := len(g.host.askedReaders()); n != 1 {
		t.Fatalf("%d checkouts, want the one before the session", n)
	}
}

func TestABoxStartAfterARunnerRestartChecksOutAndSetsUpInTheDirectoryItsSpecNames(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	spec := &wire.BoxSpec{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, Dir: "shop-web", Setup: "make setup", Proxies: start.Proxies}
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: spec}, nil); err != nil {
		t.Fatal(err)
	}
	if asked := g.host.asked(); len(asked) != 1 || asked[0].Dir != "shop-web" {
		t.Fatalf("checkouts %+v, want one in shop-web", asked)
	}
	if setups := g.host.askedSetups(); len(setups) != 1 || setups[0].Dir != "shop-web" {
		t.Fatalf("setups %+v, want one in shop-web", setups)
	}
	var ex wire.BoxExecStarted
	if err := call(g.ctx, s, wire.KindBoxExec, wire.BoxExec{Fence: start.Fence, Dir: "shop-web", Command: "make test"}, &ex); err != nil {
		t.Fatal(err)
	}
	if e := g.host.execOf(domain.MainBox, ex.N); e == nil || e.dir != "shop-web" {
		t.Fatalf("exec %d is %+v, want it in shop-web", ex.N, e)
	}
}

func (h *fakeHost) gatedReader(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	if h.onReader != nil {
		h.onReader(c)
	}
	if h.readerGate != nil {
		select {
		case <-h.readerGate:
		case <-ctx.Done():
			h.mu.Lock()
			h.events = append(h.events, "reader-ended")
			h.mu.Unlock()
			return runner.CheckedOut{}, fmt.Errorf("fake host: %w", ctx.Err())
		}
	}
	return h.readerCheckout(c)
}

func (h *fakeHost) Place(_ context.Context, p runner.Place) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.places = append(h.places, p)
	h.events = append(h.events, "place "+p.Dir)
	return fakeHead, nil
}

func (h *fakeHost) placed() []runner.Place {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Place(nil), h.places...)
}

func (h *fakeHost) order() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}
