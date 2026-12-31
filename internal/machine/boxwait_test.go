package machine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// waitsFor is the one note a task waiting for Box api has while task by works in it.
func waitsFor(by domain.TaskID) string {
	return domain.NoteText(domain.PhaseQueuedForMachine, "Box api has task "+string(by)+" working in it. This task starts once that one ends.")
}

// finish ends id in its Box and lets one pass give the Box back.
func (k *keepRig) finish(id domain.TaskID) {
	k.listDesk(id)
	k.end(id)
	k.pass()
	k.unlist(id)
}

func TestTwoTasksWaitingForABoxStartInTheOrderAskedAsItIsGivenBack(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.place()
	k.clock.Advance(time.Second)
	k.queueIn("t3", b.Key)
	k.clock.Advance(time.Second)
	k.queueIn("t2", b.Key)
	k.place()
	k.place()
	for _, id := range []domain.TaskID{"t3", "t2"} {
		if got := k.load(id); got.State != domain.Queued || len(k.startsOf(id)) != 0 || countOf(k.noteTexts(id), waitsFor("t1")) != 1 {
			t.Fatalf("%s is %s with %d starts and notes %q, want queued with one note %q", id, got.State, len(k.startsOf(id)), k.noteTexts(id), waitsFor("t1"))
		}
	}
	k.finish("t1")
	k.place()
	if got, _ := k.boxRow(b.Key); got.Task != "t3" || len(k.startsOf("t3")) != 1 || len(k.startsOf("t2")) != 0 {
		t.Fatalf("Box api reads %q, t3 has %d starts and t2 %d, want t3 first", got.Task, len(k.startsOf("t3")), len(k.startsOf("t2")))
	}
	k.place()
	if n := countOf(k.noteTexts("t2"), waitsFor("t3")); n != 1 {
		t.Errorf("t2 has notes %q, want one note %q", k.noteTexts("t2"), waitsFor("t3"))
	}
	k.finish("t3")
	k.place()
	if starts := k.startsOf("t2"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) {
		t.Fatalf("t2 was sent %+v once t3 ended, want one start in Box api", starts)
	}
}

func TestATaskWaitingForABoxThatWasDeletedFailsWithTheSentence(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.place()
	k.queueIn("t2", b.Key)
	k.place()
	if err := k.mem.SetBoxState(context.Background(), b.Key, "r1", domain.HeldBoxDeleted, k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	k.place()
	const want = "Box api was deleted, so a task cannot start in it."
	if got := k.load("t2"); got.State != domain.Failed || got.Failure != want || len(k.startsOf("t2")) != 0 {
		t.Fatalf("t2 is %s, %q, with %d starts, want failed with %q", got.State, got.Failure, len(k.startsOf("t2")), want)
	}
}

func TestTheLoserOfARaceForAFreeBoxWaitsBehindTheWinnerWithOneNote(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.queueIn("t2", b.Key)
	k.place()
	k.place()
	k.place()
	got := k.load("t2")
	if row, _ := k.boxRow(b.Key); row.Task != "t1" || got.State != domain.Queued || len(k.startsOf("t2")) != 0 || countOf(k.noteTexts("t2"), waitsFor("t1")) != 1 {
		t.Fatalf("Box api reads %q, t2 is %s with %d starts and notes %q, want t2 queued with one note %q", row.Task, got.State, len(k.startsOf("t2")), k.noteTexts("t2"), waitsFor("t1"))
	}
	if slices.Contains(k.link.held, "t2") {
		t.Errorf("t2 holds a launch while it waits")
	}
}

func TestAStartThatWaitsInABoxWithATaskInItIsTakenAndEveryOtherRefusalStays(t *testing.T) {
	k, b := claimRig(t)
	ctx := context.Background()
	if err := k.mem.ClaimBox(ctx, b.Key, "41", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := k.h.c.BoxToStartIn(ctx, "kai", "api", true); err != nil || got.Task != "41" {
		t.Errorf("a waiting start in Box api: task %q, %v, want it behind task 41", got.Task, err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "mia", "1", true); !errors.Is(err, domain.ErrNotBoxOwner) {
		t.Errorf("mia's waiting start in kai's Box: %v, want not its owner", err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "web", true); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a waiting start in a Box kai has not: %v, want not found", err)
	}
	if err := k.mem.MoveBox(ctx, b.Key, domain.HeldBoxRunning, domain.HeldBoxFailed, "the disk broke", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "api", true); refusalOf(err) != "Box api failed, so a task cannot start in it: the disk broke" {
		t.Errorf("a waiting start in a failed Box: %v, want the refusal", err)
	}
}
