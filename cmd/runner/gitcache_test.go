package main

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

var shopRepo = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}

func gitCacheNotes(lines []wire.TaskWatchLine, task string) []string {
	var out []string
	for _, l := range lines {
		if phase, _ := domain.NotePhase(l.Text); l.Task == task && l.Part == wire.NotePart && phase == domain.PhaseGitCache {
			out = append(out, l.Text)
		}
	}
	return out
}

func TestALazyStartFillsTheMirrorChecksOutThroughItAndNotesItOnceBeforeTheSession(t *testing.T) {
	g := newRig(t)
	g.host.fillUse = fakeHit()
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	for range 2 {
		if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
			t.Fatal(err)
		}
	}
	fills := g.host.askedFills()
	if len(fills) != 1 || fills[0].Fence != start.Fence || fills[0].Repo != shopRepo || fills[0].URL != "https://github.com/example-org/shop-web.git" {
		t.Fatalf("fills %+v, want one of the task's own repository through its launch", fills)
	}
	if fills[0].GitCache != runnerConfig(g.portal.Agent(), g.host, sessions{}, "").GitCache {
		t.Errorf("the fill was given %+v, want the runner's configuration", fills[0].GitCache)
	}
	readers := g.host.askedReaders()
	if len(readers) == 0 || readers[0].Reader.Mirror != shopRepo || readers[0].Reader.MirrorBound != domain.DefaultGitCacheLimits().CheckoutBound {
		t.Fatalf("the checkout before the Box was %+v, want it through the mirror with the bound of the default branch's tip", readers)
	}
	noteOnceBeforeTheSession(t, g.notesOn(t, s), fakeHit().Checked(fakeMirrorCheckout(), fills[0].GitCache.Limits).Note())
	if got := boxState(t, g, "t1"); got != "not listed" {
		t.Fatalf("the Box is %s when the git cache note is sent, want none yet", got)
	}
}

func noteOnceBeforeTheSession(t *testing.T, notes []wire.TaskWatchLine, want string) {
	t.Helper()
	if got := gitCacheNotes(notes, "t1"); len(got) != 1 || got[0] != want {
		t.Fatalf("git cache notes %q, want the one %q", got, want)
	}
	texts := make([]string, len(notes))
	for i, n := range notes {
		texts[i] = n.Text
	}
	if at, prompt := slices.Index(texts, want), slices.Index(texts, domain.PhasePrompt); at < 0 || prompt < at {
		t.Fatalf("notes %q: the git cache note does not come before the session's", texts)
	}
}

func TestAFillThatFailsLeavesTheTaskRunningAndSaysNotUsedWithTheReason(t *testing.T) {
	for name, fail := range map[string]func(h *fakeHost){
		"git failed": func(h *fakeHost) {
			h.fillUse = domain.NewGitCacheNotUsed("fatal: unable to access the repository: 403")
		},
		"request refused": func(h *fakeHost) { h.failFill = "fatal: unable to access the repository: 403" },
		"lock held too long": func(h *fakeHost) {
			h.fillUse = domain.NewGitCacheNotUsed("another start was filling the mirror for more than 600 s; fatal: unable to access the repository: 403")
		},
	} {
		t.Run(name, func(t *testing.T) { startsPastAFailedFill(t, fail) })
	}
}

func startsPastAFailedFill(t *testing.T, fail func(h *fakeHost)) {
	g := newRig(t)
	fail(g.host)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil); err != nil {
		t.Fatalf("the start failed with the fill: %v", err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if r := g.host.askedReaders(); len(r) != 1 || r[0].Reader.Mirror != (domain.Repo{}) {
		t.Fatalf("checkouts before the Box %+v, want one without the mirror", r)
	}
	got := gitCacheNotes(g.notesOn(t, s), "t1")
	if len(got) != 1 || !strings.Contains(got[0], "not used.") || !strings.Contains(got[0], "unable to access the repository: 403") {
		t.Fatalf("git cache notes %q, want one saying not used with git's reason", got)
	}
	if g.host.removedMirrors() != nil {
		t.Errorf("a fill that failed removed the mirror: %v", g.host.removedMirrors())
	}
}

func TestAMirrorTheCheckoutFoundBrokenIsNotedAndRemovedSoTheNextStartFillsAgain(t *testing.T) {
	g := newRig(t)
	g.host.mirrorCheckout = domain.MirrorCheckout{Seconds: 3, FetchedBytes: 90_000, Failed: true, Stderr: "fatal: bad object HEAD"}
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil); err != nil {
		t.Fatal(err)
	}
	got := gitCacheNotes(g.notesOn(t, s), "t1")
	if len(got) != 1 || !strings.Contains(got[0], "broken.") || !strings.Contains(got[0], "bad object HEAD") {
		t.Fatalf("git cache notes %q, want one saying the mirror is broken and why", got)
	}
	if rm := g.host.removedMirrors(); len(rm) != 1 || !slices.Equal(rm[0], []domain.Repo{shopRepo}) {
		t.Fatalf("mirrors removed %v, want the task's own", rm)
	}
}

func TestAFillThatFindsTheMirrorCorruptChecksOutWithoutItAndRemovesIt(t *testing.T) {
	g := newRig(t)
	g.host.fillUse = domain.NewGitCacheBroken("the fill failed in the mirror: fatal: index-pack failed")
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil); err != nil {
		t.Fatal(err)
	}
	if r := g.host.askedReaders(); len(r) != 1 || r[0].Reader.Mirror != (domain.Repo{}) {
		t.Fatalf("checkouts before the Box %+v, want one without the mirror", r)
	}
	if got := gitCacheNotes(g.notesOn(t, s), "t1"); len(got) != 1 || !strings.Contains(got[0], "broken.") || !strings.Contains(got[0], "index-pack failed") {
		t.Fatalf("git cache notes %q, want one saying the mirror is broken and why", got)
	}
	if rm := g.host.removedMirrors(); len(rm) != 1 || !slices.Equal(rm[0], []domain.Repo{shopRepo}) {
		t.Fatalf("mirrors removed %v, want the task's own", rm)
	}
}

func TestACheckoutThatFailsWithoutTheMirrorTooKeepsTheMirrorAndFailsTheStart(t *testing.T) {
	g := newRig(t)
	g.host.failReader = "fatal: reference is not a tree: c0ffee"
	g.host.mirrorCheckout = domain.MirrorCheckout{Failed: true, Stderr: g.host.failReader}
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, lazyStart("t1"), nil); err == nil || !strings.Contains(err.Error(), g.host.failReader) {
		t.Fatalf("the start answered %v, want the checkout's own reason", err)
	}
	if rm := g.host.removedMirrors(); rm != nil {
		t.Fatalf("a checkout that failed without the mirror too removed it: %v", rm)
	}
}

func TestAPullRequestStartChecksOutThroughTheMirrorWithNoByteBound(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	start.Ref, start.Commit = "refs/pull/7/head", "c0ffee1234567"
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if r := g.host.askedReaders(); len(r) != 1 || r[0].Reader.Mirror != shopRepo || r[0].Reader.MirrorBound != 0 {
		t.Fatalf("checkouts before the Box %+v, want one through the mirror with no byte bound", r)
	}
}

func TestTwoStartsTogetherFillAtOnceAndEachNotesItsOwnUse(t *testing.T) {
	g := newRig(t)
	g.slots = 2
	g.host.fillGate, g.host.fillBegun = make(chan struct{}), make(chan struct{}, 2)
	s, stop := g.startFake()
	defer stop()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, task := range []string{"t1", "t2"} {
		wg.Go(func() { errs[i] = call(g.ctx, s, wire.KindTaskStart, lazyStart(task), nil) })
	}
	for range 2 {
		select {
		case <-g.host.fillBegun:
		case <-g.ctx.Done():
			t.Fatal("the second fill did not begin while the first waited")
		}
	}
	close(g.host.fillGate)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	lines := watch(t, g.ctx, s)
	var both string
	for _, task := range []string{"t1", "t2"} {
		both += await(t, g.ctx, lines, "the git cache note of "+task, func(l wire.TaskWatchLine) bool {
			return len(gitCacheNotes([]wire.TaskWatchLine{l}, task)) == 1
		}).Text
	}
	if !strings.Contains(both, "first fill.") || !strings.Contains(both, "hit.") {
		t.Fatalf("git cache notes %q, want one first fill and one hit", both)
	}
}

func TestAStartOfAPortalBeforeLazyBoxesAsksNoFillAndSendsNoGitCacheNote(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	if f := g.host.askedFills(); len(f) != 0 {
		t.Fatalf("fills %+v, want none for a Box made at once", f)
	}
	if got := gitCacheNotes(g.notesOn(t, s), "t1"); len(got) != 0 {
		t.Fatalf("git cache notes %q, want none", got)
	}
}

func TestAWarmBuildFillsTheMirrorWithTheRunnersConfiguration(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil); err != nil {
		t.Fatal(err)
	}
	asked := g.host.askedBuilds()
	if len(asked) != 1 || asked[0].GitCache != runnerConfig(g.portal.Agent(), g.host, sessions{}, "").GitCache || asked[0].GitCache.Wait == 0 {
		t.Fatalf("the build was given %+v, want the runner's git cache configuration", asked)
	}
}

func TestTheFreeFloorFlagSetsTheGitCacheFloorAndTheRestKeepTheirDefaults(t *testing.T) {
	o, err := parse([]string{"-portal", "ws://p", "-id", "m1", "-key", "k", "-git-cache-free-floor", "1000"})
	if err != nil {
		t.Fatal(err)
	}
	got := o.config(link.AgentConfig{Runner: "m1"}, &fakeHost{}, sessions{}).GitCache
	want := domain.DefaultGitCacheLimits()
	want.FreeFloor = 1000
	if got.Limits != want || got.Wait <= 0 {
		t.Fatalf("the runner's git cache is %+v, want %+v and a wait", got, want)
	}
}

var _ runner.Host = (*fakeHost)(nil)
