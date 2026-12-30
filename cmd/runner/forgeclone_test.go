package main

import (
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

var docsSite = wire.Repo{Host: "github.com", Path: "example-org/docs-site"}

func cloneAsk(start wire.TaskStart, repo wire.Repo, ref, commit string) wire.ForgeClone {
	return wire.ForgeClone{Fence: start.Fence, Repo: wire.RepoStart{Repo: repo, Ref: ref, Commit: commit}, Images: &portalImages}
}

// cloneOf asks for a clone and sends its answer, or why it failed, once it ends.
func cloneOf(g *rig, ask wire.ForgeClone) <-chan cloneEnd {
	out := make(chan cloneEnd, 1)
	go func() {
		var got wire.ForgeCloneReply
		err := call(g.ctx, g.session, wire.KindForgeClone, ask, &got)
		out <- cloneEnd{got, err}
	}()
	return out
}

// wantTree checks each clone answered docs-site at the commit checked out.
func wantTree(t *testing.T, ends ...<-chan cloneEnd) {
	t.Helper()
	for _, ch := range ends {
		if e := <-ch; e.err != nil || e.got != (wire.ForgeCloneReply{Dir: "docs-site", Commit: fakeHead}) {
			t.Fatalf("a clone answered %+v, %v, want docs-site at the checked-out commit", e.got, e.err)
		}
	}
}

type cloneEnd struct {
	got wire.ForgeCloneReply
	err error
}

func TestTwoClonesOfARepositoryGrantedMidRunCheckItOutOnceBesideTheSessionAndALaterOneDoesNothing(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	begun := make(chan runner.Checkout, 4)
	g.host.onReader = func(c runner.Checkout) { begun <- c }
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	first := cloneOf(g, cloneAsk(start, docsSite, "", ""))
	c := <-begun
	if c.Dir != "docs-site" || c.Reader == nil || c.Reader.Fence != start.Fence || c.Reader.Images != portalImages || c.Ref != "" || c.Commit != "" {
		t.Fatalf("the clone checks out %+v, want docs-site beside the launch on its images at the default branch's tip", c)
	}
	if c.Guard {
		t.Fatal("a clone in a task's own Box is guarded, want it checked out as before: only a Box a person holds is")
	}
	second := cloneOf(g, cloneAsk(start, docsSite, "", ""))
	close(g.host.readerGate)
	wantTree(t, first, second)
	if e := <-cloneOf(g, cloneAsk(start, docsSite, "", fakeHead)); e.err != nil || e.got.Commit != fakeHead {
		t.Fatalf("a clone of a tree already out answered %+v, %v", e.got, e.err)
	}
	if n, places := len(g.host.askedReaders()), g.host.placed(); n != 1 || len(places) != 0 {
		t.Fatalf("three clones checked out %d times and placed %+v, want one checkout and nothing placed", n, places)
	}
	if n := g.host.madeBoxes(); n != 0 {
		t.Fatalf("a clone made %d Boxes, want none", n)
	}
}

func TestACloneWithAnotherRefWhileOneIsInFlightJoinsItAndIsRefusedUnlessItNamesItsCommit(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	begun := make(chan runner.Checkout, 4)
	g.host.onReader = func(c runner.Checkout) { begun <- c }
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	first := cloneOf(g, cloneAsk(start, docsSite, "v1.2.0", ""))
	<-begun
	other := cloneOf(g, cloneAsk(start, docsSite, "v2.0.0", ""))
	joined := []<-chan cloneEnd{cloneOf(g, cloneAsk(start, docsSite, "v1.2.0", "")), cloneOf(g, cloneAsk(start, docsSite, "", "")), cloneOf(g, cloneAsk(start, docsSite, fakeHead[:12], ""))}
	close(g.host.readerGate)
	wantTree(t, append(joined, first)...)
	e := <-other
	var refused *wire.Error
	want := "example-org/docs-site is recorded at 5f0e2b19c4d7 for this task, so every start of it reads that commit: call forge_clone without ref"
	if !errors.As(e.err, &refused) || refused.Code != wire.CodeRefused || refused.Msg != want {
		t.Fatalf("a clone at another ref while one was in flight answered %+v, %v, want refused: %s", e.got, e.err, want)
	}
	if n := len(g.host.askedReaders()); n != 1 {
		t.Fatalf("five clones checked out %d times, want one", n)
	}
}

func TestACloneOfARepositoryInThePrefetchJoinsItsCheckout(t *testing.T) {
	g := newRig(t)
	g.host.readerGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1", "example-org/shop-web")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	ended := cloneOf(g, cloneAsk(start, start.Repos[0].Repo, "", fakeHead))
	select {
	case e := <-ended:
		t.Fatalf("the clone answered %+v, %v with the prefetch's checkout still held", e.got, e.err)
	case <-time.After(50 * time.Millisecond):
	}
	close(g.host.readerGate)
	if e := <-ended; e.err != nil || e.got != (wire.ForgeCloneReply{Dir: "shop-web", Commit: fakeHead}) {
		t.Fatalf("the clone answered %+v, %v", e.got, e.err)
	}
	if n := len(g.host.askedReaders()); n != 1 {
		t.Fatalf("checked out %d times, want the prefetch's alone", n)
	}
}

func TestACloneChecksOutTheRefOrCommitItIsGiven(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	ui := wire.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	for _, ask := range []wire.ForgeClone{cloneAsk(start, docsSite, "v1.2.0", ""), cloneAsk(start, ui, "", fakeHead)} {
		if e := <-cloneOf(g, ask); e.err != nil {
			t.Fatal(e.err)
		}
	}
	readers := g.host.askedReaders()
	if len(readers) != 2 || readers[0].Ref != "v1.2.0" || readers[0].Commit != "" || readers[1].Commit != fakeHead || readers[1].Dir != "ui-kit" {
		t.Fatalf("checked out %+v, want docs-site at v1.2.0 and ui-kit at its commit", readers)
	}
}

func TestACloneOfAnotherLaunchOrWithARefThatReachesElsewhereNeverReachesTheHost(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1", "example-org/shop-web")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if e := <-cloneOf(g, cloneAsk(start, start.Repos[0].Repo, "", "")); e.err != nil {
		t.Fatal(e.err)
	}
	readers := len(g.host.askedReaders())
	old := cloneAsk(start, docsSite, "", "")
	old.Gen++
	other := cloneAsk(start, wire.Repo{Host: "github.com", Path: "org-b/shop-web"}, "", "")
	cases := map[string]struct {
		ask  wire.ForgeClone
		code wire.Code
	}{
		"a launch the host does not run":            {old, wire.CodeRefused},
		"a ref that is an option":                   {cloneAsk(start, docsSite, "--upload-pack=x", ""), wire.CodeBadRequest},
		"a ref that is an expression":               {cloneAsk(start, docsSite, "main^{tree}", ""), wire.CodeBadRequest},
		"no repository":                             {cloneAsk(start, wire.Repo{}, "", ""), wire.CodeBadRequest},
		"a repository whose directory another took": {other, wire.CodeRefused},
	}
	for name, c := range cases {
		if e := <-cloneOf(g, c.ask); !errors.Is(e.err, &wire.Error{Code: c.code}) {
			t.Errorf("%s: answered %v, want %s", name, e.err, c.code)
		}
	}
	if n := len(g.host.askedReaders()); n != readers {
		t.Fatalf("the host checked out %d more times, want none", n-readers)
	}
}

func TestACloneThatOutlivesItsDeadlineStopsAndSaysSo(t *testing.T) {
	g := newRig(t)
	g.cloneWait = 50 * time.Millisecond
	g.host.readerGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	e := <-cloneOf(g, cloneAsk(start, docsSite, "", ""))
	var refused *wire.Error
	want := "checking out docs-site took longer than 50ms, so it stopped"
	if !errors.As(e.err, &refused) || refused.Code != wire.CodeRefused || refused.Msg != want {
		t.Fatalf("a clone that hung answered %v, want refused: %s", e.err, want)
	}
	if ended := g.host.order(); len(ended) != 1 || ended[0] != "reader-ended" {
		t.Fatalf("the host saw %v, want the checkout ended", ended)
	}
}

func TestACloneWhileItsTaskGoesDownIsRefusedAndChecksNothingOut(t *testing.T) {
	g := newRig(t)
	g.host.downGate, g.host.downBegun = make(chan struct{}), make(chan struct{}, 1)
	s, stop := g.startFake()
	defer stop()
	g.session = s
	start := prefetchStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() { released <- call(g.ctx, s, wire.KindTaskRelease, wire.TaskRelease{Task: "t1"}, nil) }()
	<-g.host.downBegun
	e := <-cloneOf(g, cloneAsk(start, docsSite, "", ""))
	close(g.host.downGate)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(e.err, &wire.Error{Code: wire.CodeRefused}) || len(g.host.askedReaders()) != 0 {
		t.Fatalf("a clone while the task went down answered %+v, %v and checked out %+v, want refused and nothing", e.got, e.err, g.host.askedReaders())
	}
}
