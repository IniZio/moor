package machine

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func (s readStore) RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error) {
	return s.mem.RunAhead(ctx, t) //nolint:wrapcheck // a test double
}

// startMap starts a run of project-map, one task parent started or, with none, one a person ran, a second after the last.
func (k *keepRig) startMap(id domain.TaskID, parent domain.TaskID) {
	k.t.Helper()
	k.clock.Advance(time.Second)
	in := task.EventInput{
		ID: id, Repo: appRepo, Spec: domain.Spec{Name: "project-map", File: "tasks/project-map.yaml"}, Prompt: "map it",
		Event: domain.Event{Source: "run", Group: domain.EventGroup("hand-" + string(id)), Rev: domain.Revision("run-" + string(id))}, By: "ann",
	}
	if parent != "" {
		from, _ := json.Marshal(domain.TaskStartContext{Parent: parent, Saved: "project-map", Input: "need " + string(id)})
		in.Event = domain.Event{Source: domain.TaskSource, Group: domain.TaskStartGroup("need " + string(id)), Rev: domain.Revision("task-" + string(id)), Context: from}
		in.By = ""
	}
	if _, err := k.svc.StartByEvent(context.Background(), in); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) bring(id domain.TaskID) {
	k.t.Helper()
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(context.Background(), id, r); err != nil {
			k.t.Fatal(err)
		}
	}
}

func (k *keepRig) ends(id domain.TaskID, how string) {
	k.t.Helper()
	ctx := context.Background()
	var err error
	switch how {
	case "done":
		_, err = k.svc.Publish(ctx, id, task.PublishInput{Line: "mapped", EntryURL: "https://pages.example/" + string(id), Digest: string(id)})
	case "failed":
		_, err = k.svc.Report(ctx, id, task.Report{Kind: task.PartLost, Run: 1, Runner: "r1", Text: "the desk exited"})
	case "stopped":
		_, err = k.svc.Cancel(ctx, id)
	}
	if err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) wide(slots int) *keepRig {
	k.h.slots = slots
	return k
}

func TestATaskThatATaskStartedWaitsWhileAnotherRunOfItsSavedTaskLivesAndSaysWhich(t *testing.T) {
	k := newKeepRig(t).wide(3)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.startMap("t1", "")
	k.bring("t1")
	k.startMap("t2", "71")
	k.place()
	k.place()
	if got := k.load("t2"); got.State != domain.Queued {
		t.Fatalf("with a run of project-map live and a slot free the started task is %s, want queued", got.State)
	}
	if n := k.notes("t2", domain.PhaseQueuedBehind); n != 1 {
		t.Fatalf("the started task has %d notes of the wait after two placements, want one: %+v", n, k.mem.Events("t2"))
	}
	if k.lastNote("t2") != domain.NoteText(domain.PhaseQueuedBehind, "project-map #t1") {
		t.Errorf("the note says %q, want the saved task and the number of the run ahead", k.lastNote("t2"))
	}
}

func TestAWaitingStartedTaskStartsOnTheTickAfterTheRunAheadEndsHoweverItEnds(t *testing.T) {
	for _, how := range []string{"done", "failed", "stopped"} {
		t.Run(how, func(t *testing.T) {
			k := newKeepRig(t).wide(3)
			k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
			k.startMap("t1", "")
			k.bring("t1")
			k.startMap("t2", "71")
			k.place()
			if got := k.load("t2"); got.State != domain.Queued {
				t.Fatalf("while the run ahead lives the started task is %s, want queued", got.State)
			}
			k.ends("t1", how)
			if got := k.load("t1"); got.State.Live() {
				t.Fatalf("the run ahead is still %s after it ended %s", got.State, how)
			}
			k.place()
			if got := k.load("t2"); got.State != domain.Running {
				t.Fatalf("after the run ahead ended %s the started task is %s, want running", how, got.State)
			}
		})
	}
}

func TestStartedTasksTakeTheirTurnInTheOrderTheyWereStarted(t *testing.T) {
	k := newKeepRig(t).wide(4)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.startMap("t1", "")
	k.bring("t1")
	for _, id := range []domain.TaskID{"t2", "t3", "t4"} {
		k.startMap(id, "71")
	}
	k.place()
	for _, id := range []domain.TaskID{"t2", "t3", "t4"} {
		if got := k.load(id); got.State != domain.Queued {
			t.Fatalf("behind the first run task %s is %s, want queued", id, got.State)
		}
	}
	k.ends("t1", "failed")
	k.place()
	k.expectStates(map[domain.TaskID]domain.State{"t2": domain.Running, "t3": domain.Queued, "t4": domain.Queued})
	k.ends("t2", "stopped")
	k.place()
	k.expectStates(map[domain.TaskID]domain.State{"t3": domain.Running, "t4": domain.Queued})
	k.ends("t3", "done")
	k.place()
	k.expectStates(map[domain.TaskID]domain.State{"t4": domain.Running})
}

func (k *keepRig) expectStates(want map[domain.TaskID]domain.State) {
	k.t.Helper()
	for id, state := range want {
		if got := k.load(id); got.State != state {
			k.t.Errorf("task %s is %s, want %s", id, got.State, state)
		}
	}
}

func TestARunThatNoTaskStartedIsNotHeldBehindALiveRunOfItsSavedTask(t *testing.T) {
	k := newKeepRig(t).wide(3)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.startMap("t1", "")
	k.bring("t1")
	k.startMap("t2", "")
	k.place()
	if got := k.load("t2"); got.State != domain.Running {
		t.Fatalf("a run started by hand beside a live run is %s, want running as before", got.State)
	}
	if n := k.notes("t2", domain.PhaseQueuedBehind); n != 0 {
		t.Errorf("a run started by hand has %d notes of a wait", n)
	}
}

func TestAStartedTaskIsNotHeldByARunMadeAfterItNorByAnotherSavedTaskOrRepository(t *testing.T) {
	k := newKeepRig(t).wide(5)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	other := task.EventInput{
		ID: "o1", Repo: appRepo, Spec: domain.Spec{Name: "regression-check", File: "tasks/regression-check.yaml"}, Prompt: "p", By: "ann",
		Event: domain.Event{Source: "run", Group: "hand", Rev: "run-o1"},
	}
	elsewhere := task.EventInput{
		ID: "o2", Repo: domain.Repo{Host: "forge.example", Path: "acme/other"}, Spec: domain.Spec{Name: "project-map", File: "tasks/project-map.yaml"}, Prompt: "p", By: "ann",
		Event: domain.Event{Source: "run", Group: "hand", Rev: "run-o2"},
	}
	for _, in := range []task.EventInput{other, elsewhere} {
		if _, err := k.svc.StartByEvent(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		k.bring(in.ID)
	}
	k.startMap("t1", "71")
	k.startMap("t2", "")
	k.place()
	k.expectStates(map[domain.TaskID]domain.State{"t1": domain.Running})
}

func TestAWaitingStartedTaskStaysHeldForAHoldingThatReadsTheStoreAnew(t *testing.T) {
	k := newKeepRig(t).wide(3)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.startMap("t1", "")
	k.bring("t1")
	k.startMap("t2", "71")
	k.place()
	again := &holding{c: k.h.c, id: "r1", link: k.link, log: k.h.log, slots: 3, starting: map[domain.TaskID]bool{}}
	if err := again.place(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := k.load("t2"); got.State != domain.Queued {
		t.Fatalf("after a restart the started task is %s, want queued", got.State)
	}
	k.ends("t1", "failed")
	if err := again.place(context.Background()); err != nil {
		t.Fatal(err)
	}
	again.wg.Wait()
	if got := k.load("t2"); got.State != domain.Running {
		t.Fatalf("after the run ahead ended the started task is %s, want running", got.State)
	}
}

func (k *keepRig) lastNote(id domain.TaskID) string {
	last := ""
	for _, r := range k.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil {
			last = d.Text
		}
	}
	return last
}
