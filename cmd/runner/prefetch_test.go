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
	spec := &wire.BoxSpec{Repo: start.Repos[0].Repo, Setup: "make setup", Proxies: start.Proxies}
	replies := make(chan wire.BoxStartReply, 1)
	errs := make(chan error, 1)
	go func() {
		var got wire.BoxStartReply
		errs <- call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: spec}, &got)
		replies <- got
	}()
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
	if got := strings.Join(g.host.order(), " "); got != "reader-ended down" {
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
