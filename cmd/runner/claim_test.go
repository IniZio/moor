package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func inStart() wire.TaskStart {
	s := startMsg("t1", 1, 1)
	held := heldMake().Fence
	s.LazyBox, s.Setup, s.In = true, "make setup", &held
	return s
}

func TestAStartInAHeldBoxBringsUpTheDeskAndChecksOutAndSetsUpInThatBox(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	var got wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, inStart(), &got); err != nil {
		t.Fatal(err)
	}
	up := g.host.upped[len(g.host.upped)-1]
	if up.Fence.Task != "t1" || up.In != "box-7" {
		t.Errorf("the start brought up %+v, want t1's launch in box-7", up)
	}
	wantCheckedOutInHeldBox(t, g)
	setups := g.host.askedSetups()
	if len(setups) != 1 || setups[0].Task != "box-7" || setups[0].Dir != "shop-web" || setups[0].Line != "make setup" {
		t.Errorf("set up %+v, want make setup in box-7's shop-web", setups)
	}
	if got.Commit != fakeHead {
		t.Errorf("the start answered commit %q, want %q", got.Commit, fakeHead)
	}
	if parts := listedParts(t, g, s); !slices.Equal(parts, append(slices.Clone(heldPartNames), inPartNames...)) {
		t.Errorf("the host lists %v, want the held Box's parts and t1's desk and proxy", parts)
	}
}

// wantCheckedOutInHeldBox checks the one checkout was shop-web's, guarded, in box-7's running Box.
func wantCheckedOutInHeldBox(t *testing.T, g *rig) {
	t.Helper()
	co := g.host.asked()
	if len(co) != 1 || co[0].Task != "box-7" || co[0].Dir != "shop-web" || !co[0].Guard || co[0].Reader != nil {
		t.Fatalf("checked out %+v, want shop-web guarded in box-7's Box", co)
	}
	if readers := g.host.askedReaders(); len(readers) != 0 {
		t.Errorf("checked out %+v before a Box, want none: the held Box runs", readers)
	}
}

func TestAPrefetchStartInAHeldBoxChecksEachRepositoryOutInItsOwnFolderThere(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	start := prefetchStart("t1", "example-org/shop-web", "oursky/handbook")
	held := heldMake().Fence
	start.In = &held
	var got wire.TaskStartReply
	if err := call(g.ctx, s, wire.KindTaskStart, start, &got); err != nil {
		t.Fatal(err)
	}
	co := g.host.asked()
	if len(co) != 2 || co[0].Task != "box-7" || co[0].Dir != "shop-web" || co[1].Dir != "handbook" {
		t.Fatalf("checked out %+v, want shop-web and handbook in box-7's Box", co)
	}
	if places := g.host.placed(); len(places) != 0 {
		t.Errorf("placed %+v, want nothing written into the held Box's folders before their checkout", places)
	}
	if got.Prefetched == nil || len(got.Prefetched.Commits) != 2 || got.Prefetched.Commits[1].Commit != fakeHead {
		t.Errorf("the start answered %+v, want each repository's commit", got.Prefetched)
	}
}

func TestAStartInAHeldBoxRefusesAFolderMoorDidNotCheckOutWithItsSentence(t *testing.T) {
	g := newRig(t)
	want := "/workspace/shop-web in this Box holds a checkout that moor did not make. Move or remove it, or start the task in another Box."
	g.host.refuseCheckout = want
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	err := call(g.ctx, s, wire.KindTaskStart, inStart(), &wire.TaskStartReply{})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeRefused || we.Msg != want {
		t.Fatalf("the start gave %v, want it refused with %q alone", err, want)
	}
}

func TestAStartInAHeldBoxThatDoesNotRunIsRefusedPlainly(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	err := call(g.ctx, s, wire.KindTaskStart, inStart(), &wire.TaskStartReply{})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeRefused || we.Msg != "The Box this task works in is not running. Start the Box, then start the task again." {
		t.Fatalf("a start in a Box the host does not run gave %v, want it refused plainly", err)
	}
	if n := len(g.host.upped); n != 0 {
		t.Errorf("the refused start brought up %d launches, want none", n)
	}
}

func TestACloneUnderAHeldBoxsFenceRefusesAFolderMoorDidNotCheckOut(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	g.session = s
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	if e := <-cloneOf(g, wire.ForgeClone{Fence: heldMake().Fence, Repo: wire.RepoStart{Repo: docsSite}, Images: &portalImages}); e.err != nil {
		t.Fatalf("the clone gave %v", e.err)
	}
	readers := g.host.askedReaders()
	if len(readers) != 1 || readers[0].Dir != "docs-site" || !readers[0].Guard {
		t.Fatalf("the clone checked out %+v, want docs-site guarded, as a person's own clone may sit there", readers)
	}
}

// firstTaskLeft writes what a first task's desk leaves in the held Box's share: the id its launcher resumes, a page it
// published, and the record of a command still running in the Box.
func firstTaskLeft(g *rig) {
	g.host.Put("/share/claude/session", "ca3da7eb-043d-478d-99e9-2247d2444afd\n")
	g.host.Put("/share/publish/req.1/index.html", "<p>t1's result</p>")
	g.host.Put("/share/box/main/1.cmd", "npm run dev")
}

func shareHas(t *testing.T, g *rig, p string) bool {
	t.Helper()
	r, err := g.host.OpenShare(g.ctx, "", p)
	if err != nil {
		return false
	}
	_ = r.Close()
	return true
}

func TestASecondTasksFirstStartInAHeldBoxFindsNothingTheFirstTaskLeftInTheShare(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	first := inStart()
	if err := call(g.ctx, s, wire.KindTaskStart, first, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	firstTaskLeft(g)
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: first.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	second := inStart()
	second.Fence = wire.Fence{Task: "t2", Run: 1, Gen: 1}
	if err := call(g.ctx, s, wire.KindTaskStart, second, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/share/claude/session", "/share/publish/req.1/index.html"} {
		if shareHas(t, g, p) {
			t.Errorf("t2's first start in box-7 found %s, which t1 left", p)
		}
	}
	if !shareHas(t, g, "/share/box/main/1.cmd") {
		t.Errorf("t2's start removed the record of a command the Box still runs")
	}
}

func TestARepeatedStartAndARevivedStartOfATaskInAHeldBoxKeepItsOwnShare(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	start := inStart()
	if err := call(g.ctx, s, wire.KindTaskStart, start, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	firstTaskLeft(g)
	if err := call(g.ctx, s, wire.KindTaskStart, start, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	if !shareHas(t, g, "/share/claude/session") || !shareHas(t, g, "/share/publish/req.1/index.html") {
		t.Errorf("t1's start sent again lost its own session id or published page")
	}
	stop()
	g.reboot(t, "t1")
	s, stop = g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	if !shareHas(t, g, "/share/claude/session") || !shareHas(t, g, "/share/publish/req.1/index.html") {
		t.Errorf("t1's revive lost its own session id or published page")
	}
}

// heldStart is task's start by prefetch in box-7 with shop-web's setup line, as the portal sends it.
func heldStart(task, line string) wire.TaskStart {
	start := prefetchStart(task, "example-org/shop-web")
	held := heldMake().Fence
	start.In, start.Repo, start.Setup = &held, start.Repos[0].Repo, line
	return start
}

// startInHeld makes box-7 when it is not made yet and starts task in it with line.
func startInHeld(t *testing.T, g *rig, s *link.Session, task, line string) {
	t.Helper()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, heldStart(task, line), &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
}

func TestTheFirstTaskInAHeldBoxRunsItsSetupLineOnceBeforeItsAgentStarts(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 1)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- call(g.ctx, s, wire.KindTaskStart, heldStart("t1", "make setup"), &wire.TaskStartReply{})
	}()
	<-g.host.setupBegun
	if n := len(g.desks.core("t1").Terminals()); n != 0 {
		t.Errorf("%d sessions while the setup line runs, want the agent to wait for it", n)
	}
	close(g.host.setupGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := len(g.desks.core("t1").Terminals()); n != 1 {
		t.Errorf("%d sessions after the start, want the agent started", n)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, heldStart("t1", "make setup"), &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	setups := g.host.askedSetups()
	if len(setups) != 1 || setups[0].Task != "box-7" || setups[0].Dir != "shop-web" || setups[0].Line != "make setup" {
		t.Fatalf("set up %+v, want make setup once in box-7's shop-web", setups)
	}
	if n := g.host.madeBoxes(); n != 1 {
		t.Errorf("made %d Boxes, want box-7 alone: the task works in it", n)
	}
}

func TestAHeldStartCutShortDuringItsSetupLineRunsTheLineWhenSentAgain(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	s, stop := g.startFake()
	if err := call(g.ctx, s, wire.KindBoxMake, heldMake(), &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	stop()
	g.cutMidStart(heldStart("t1", "make setup"), g.host.setupBegun)
	close(g.host.setupGate)

	s, stop = g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, heldStart("t1", "make setup"), &wire.TaskStartReply{}); err != nil {
		t.Fatalf("the start sent again after the restart: %v", err)
	}
	if setups, n := g.host.askedSetups(), g.host.ranSetups(); len(setups) != 2 || n != 1 {
		t.Fatalf("set up %+v, %d ended, want the line asked again and ended once", setups, n)
	}
}

func TestASecondTaskInAHeldBoxFindsTheTreeSetUpAndRunsNoSetup(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	startInHeld(t, g, s, "t1", "make setup")
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	startInHeld(t, g, s, "t2", "make setup")
	if setups := g.host.askedSetups(); len(setups) != 1 {
		t.Fatalf("set up %+v, want t1's line alone: t2 found the tree set up", setups)
	}
}

func TestATaskInAHeldBoxWithNoSetupLineRunsNone(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	startInHeld(t, g, s, "t1", "")
	if setups, n := g.host.askedSetups(), g.host.madeBoxes(); len(setups) != 0 || n != 1 {
		t.Errorf("set up %+v and made %d Boxes, want no setup and box-7 alone", setups, n)
	}
}

func TestAFailedSetupInAHeldBoxIsNotedTheTaskStartsAndASecondTaskRunsNone(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "exit status 2"
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	startInHeld(t, g, s, "t1", "make setup")
	await(t, g.ctx, lines, "the failed line noted", phaseIs("t1", domain.PhaseSetupFailed))
	if n := len(g.desks.core("t1").Terminals()); n != 1 {
		t.Errorf("%d sessions after a failed setup, want the agent started", n)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	startInHeld(t, g, s, "t2", "make setup")
	if n := len(g.host.askedSetups()); n != 1 {
		t.Errorf("the line ran %d times, want once: a failed line counts as ended", n)
	}
}
