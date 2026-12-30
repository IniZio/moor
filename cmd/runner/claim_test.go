package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// inStart is a start of t1 in the held Box heldMake makes.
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
