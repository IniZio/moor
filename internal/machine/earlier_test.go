package machine

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// prRun starts a run of a spec on a pull request, brings it up on r1 and leaves the runner holding its containers.
// An earlier run of the same pull request is not superseded, since the spec does not cancel in-progress runs.
func (k *keepRig) prRun(id domain.TaskID, pr domain.EventGroup, rev domain.Revision) {
	k.t.Helper()
	ctx := context.Background()
	in := task.EventInput{
		ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "evidence", File: "specs/evidence.yaml"},
		Event: domain.Event{Source: "forge", Group: pr, Rev: rev}, Prompt: "show it",
	}
	if _, err := k.svc.StartByEvent(ctx, in); err != nil {
		k.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(ctx, id, r); err != nil {
			k.t.Fatal(err)
		}
	}
	k.link.held = append(k.link.held, string(id))
}

func (k *keepRig) publish(id domain.TaskID) {
	k.t.Helper()
	in := task.PublishInput{Line: "it works", EntryURL: "https://pages.example/" + string(id), Digest: string(id)}
	if _, err := k.svc.Publish(context.Background(), id, in); err != nil {
		k.t.Fatal(err)
	}
}

// released lists the tasks the runner was told to release, once each.
func (k *keepRig) released() map[string]bool {
	out := map[string]bool{}
	for _, id := range k.link.rels {
		out[id] = true
	}
	return out
}

func TestAnEarlierRunOfAPullRequestIsReleasedAfterThirtyMinutesAndTheNewestIsKept(t *testing.T) {
	k := newKeepRig(t)
	k.prRun("run1", "pr-90", "a1")
	k.publish("run1")
	k.clock.Advance(time.Minute)
	k.prRun("run2", "pr-90", "b2")
	k.publish("run2")
	k.prRun("other", "pr-91", "c3")
	k.publish("other")
	k.clock.Advance(domain.EarlierRunKeep - 2*time.Minute)
	k.reconcile()
	if len(k.link.rels) != 0 {
		t.Fatalf("inside the 30 minutes: released %v", k.link.rels)
	}
	k.clock.Advance(time.Minute)
	k.reconcile()
	if got := k.released(); len(got) != 1 || !got["run1"] || k.rows("run1") != 1 {
		t.Fatalf("after the 30 minutes: released %v, want only the earlier run of pr-90", k.link.rels)
	}
	k.clock.Advance(window)
	k.reconcile()
	if got := k.released(); len(got) != 3 {
		t.Fatalf("after the keep window: released %v, want the newest runs too", k.link.rels)
	}
}

func TestAnEarlierRunThatEndedLongAgoIsReleasedAtOnceWhenANewerRunStarts(t *testing.T) {
	k := newKeepRig(t)
	k.prRun("run1", "pr-90", "a1")
	k.publish("run1")
	k.clock.Advance(3 * time.Hour)
	k.reconcile()
	if len(k.link.rels) != 0 {
		t.Fatalf("the newest run lost its containers: %v", k.link.rels)
	}
	k.prRun("run2", "pr-90", "b2")
	k.reconcile()
	if got := k.released(); len(got) != 1 || !got["run1"] {
		t.Fatalf("released %v, want the earlier run at once", k.link.rels)
	}
}

func TestASteerInsideThirtyMinutesKeepsAnEarlierRunAsALiveTask(t *testing.T) {
	k := newKeepRig(t)
	k.prRun("run1", "pr-90", "a1")
	k.publish("run1")
	k.prRun("run2", "pr-90", "b2")
	k.clock.Advance(domain.EarlierRunKeep - time.Second)
	if _, err := k.svc.Steer(context.Background(), "run1"); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(domain.EarlierRunKeep)
	k.reconcile()
	if got := k.load("run1"); got.State != domain.Running || len(k.link.rels) != 0 {
		t.Fatalf("run1 is %s and %v were released, want a live task whose containers stay", got.State, k.link.rels)
	}
}

func TestATaskThatFailedBeforeItsSessionStartedIsReleasedAtOnce(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	in := task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}
	if _, err := k.svc.StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.PartFailed, Run: 1, Runner: "r1", Text: "setup failed"}); err != nil {
		t.Fatal(err)
	}
	k.link.held = append(k.link.held, "t1")
	k.reconcile()
	if len(k.link.rels) != 1 || k.rows("t1") != 1 || k.link.count(wire.KindTaskStop) != 0 {
		t.Fatalf("released %v with %d rows: a task with no session should lose its containers at once", k.link.rels, k.rows("t1"))
	}
}
