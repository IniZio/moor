package warm_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// ended is a copy of the Prepare task, ended as a person or a failure ends it.
func ended(t domain.Task) domain.Task {
	t.State = domain.Done
	return t
}

type end struct {
	task domain.TaskID
	row  domain.WarmRow
}

// hears is what the hook of EndedWith was told, read once the service's background work is done.
func hears(r *rig) func() []end {
	var mu sync.Mutex
	var out []end
	r.svc.EndedWith(func(_ context.Context, t domain.Task, row domain.WarmRow) {
		mu.Lock()
		defer mu.Unlock()
		out = append(out, end{t.ID, row})
	})
	return func() []end {
		r.svc.Wait()
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(out)
	}
}

// Each Prepare task that a thread's Apply queued carries the thread's task in its mark, and one the Prepare now button
// queued for the same repository carries none.
func TestAPrepareAThreadsApplyQueuedIsMarkedWithTheThread(t *testing.T) {
	r, _, p := prepareRig(t)
	q, err := r.svc.BuildNowFor(context.Background(), shop, "Mia", "77")
	r.svc.Wait()
	if err != nil || !slices.Equal(q.Queued, []string{"build-1", "build-2"}) || len(p.starts) != 2 {
		t.Fatalf("BuildNowFor: %+v, %v, %d starts, want a Prepare on each machine", q, err, len(p.starts))
	}
	for _, s := range p.starts {
		if s.Mark.Asked != "77" || s.By != "Mia" {
			t.Errorf("start %+v, want it marked with thread 77 and started by Mia", s)
		}
	}
	r2, _, p2 := prepareRig(t)
	if _, err := r2.buildNow(shop); err != nil || len(p2.starts) != 2 || p2.starts[0].Mark.Asked != "" || p2.starts[1].Mark.Asked != "" {
		t.Errorf("the button's starts %+v, %v, want no thread in either mark", p2.starts, err)
	}
}

// A marked Prepare tells the hook once it ended with its state, ready or failed with its reason.
func TestAMarkedPrepareTellsItsEndWithTheStateItMade(t *testing.T) {
	r, _, p := prepareRig(t)
	told := hears(r)
	if _, err := r.svc.BuildNowFor(context.Background(), shop, "Mia", "77"); err != nil {
		t.Fatal(err)
	}
	r.svc.Wait()
	ready, failed := p.tasks[0], p.tasks[1]
	r.step(ready, domain.PrepareStep{From: domain.WarmPreparing})
	r.step(ready, domain.PrepareStep{From: domain.WarmSaving, State: domain.WarmState{Image: "img", Volume: "vol", BuiltAt: r.clock.Now()}})
	r.step(ready, domain.PrepareStep{From: domain.WarmChecking})
	r.step(failed, domain.PrepareStep{From: domain.WarmPreparing, Failure: "make: *** [setup] Error 2"})
	r.svc.TaskEnded(ended(ready))
	r.svc.TaskEnded(ended(failed))
	got := map[domain.TaskID]domain.WarmRow{}
	for _, e := range told() {
		got[e.task] = e.row
	}
	if len(got) != 2 || got[ready.ID].Phase != domain.WarmReady || got[failed.ID].Phase != domain.WarmFailed || got[failed.ID].Failure != "make: *** [setup] Error 2" {
		t.Errorf("told %+v, want a ready state of task %s and a failed one with its reason of task %s", got, ready.ID, failed.ID)
	}
}

// A Prepare no thread asked for, as the Prepare now button queues one, tells the hook nothing when it ends.
func TestAPrepareNoThreadAskedForTellsNothingWhenItEnds(t *testing.T) {
	r, _, p := prepareRig(t)
	none := hears(r)
	if _, err := r.buildNow(shop); err != nil {
		t.Fatal(err)
	}
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing, Failure: "boom"})
	r.svc.TaskEnded(ended(p.tasks[0]))
	if got := none(); len(got) != 0 {
		t.Errorf("a Prepare the button queued told %+v, want nothing", got)
	}
}
