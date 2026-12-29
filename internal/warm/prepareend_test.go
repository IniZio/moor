package warm_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

func appliedOnTwo(t *testing.T, r *rig, p *prepareTasks) {
	t.Helper()
	if _, err := r.svc.BuildNowFor(context.Background(), shop, "Mia", "77", 9); err != nil {
		t.Fatal(err)
	}
	r.svc.Wait()
	if len(p.tasks) != 2 {
		t.Fatalf("%d Prepare tasks, want one on each machine", len(p.tasks))
	}
}

func endUnheard(p *prepareTasks) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.tasks {
		p.tasks[i].State = domain.Done
	}
}

func readyAll(r *rig, p *prepareTasks) {
	for _, task := range p.tasks {
		r.step(task, domain.PrepareStep{From: domain.WarmPreparing})
		r.step(task, domain.PrepareStep{From: domain.WarmSaving, State: domain.WarmState{Image: "img", Volume: "vol", BuiltAt: r.clock.Now()}})
		r.step(task, domain.PrepareStep{From: domain.WarmChecking})
	}
}

// Prepares that ended while a deploy stopped the portal are failed by their machines' next tick, which tells the Apply.
func TestPreparesThatEndedUnheardAreToldWhenTheirMachinesSettleThem(t *testing.T) {
	r, _, p := prepareRig(t)
	told := hears(r)
	appliedOnTwo(t, r, p)
	endUnheard(p)
	for _, s := range p.starts {
		if _, err := r.svc.Saves(context.Background(), s.Mark.Machine); err != nil {
			t.Fatal(err)
		}
		r.svc.Wait()
	}
	if got := told(); len(got) != 1 || got[0].Thread != "77" || got[0].Apply != 9 || got[0].Machines != 2 || got[0].Failed != 2 {
		t.Errorf("told %+v, want one end of Apply 9 that failed on both machines", got)
	}
}

func TestPreparesThatEndedReadyUnheardAreToldAtTheNextStart(t *testing.T) {
	r, ms, p := prepareRig(t)
	appliedOnTwo(t, r, p)
	readyAll(r, p)
	endUnheard(p)
	r.svc = warm.New(warm.Config{
		Store: r.mem, Forge: r.forge, Home: folders{r.home, []domain.Repo{{Host: "github.com", Path: "example-org/docs"}}},
		Allowed: allowed{shop}, Machines: ms, Clock: r.clock, BoxImage: "box@sha256:1",
	})
	r.svc.PrepareWith(p)
	r.svc.Start(t.Context())
	got := hears(r)()
	if len(got) == 0 {
		t.Fatal("told nothing at the start, want the end of Apply 9")
	}
	for _, e := range got {
		if e.Thread != "77" || e.Apply != 9 || e.Machines != 2 || e.Failed != 0 {
			t.Errorf("told %+v, want Apply 9 ready on both machines", e)
		}
	}
}

func TestAPrepareWhoseStateWasRemovedBeforeItsEndStillEndsItsApply(t *testing.T) {
	r, _, p := prepareRig(t)
	told := hears(r)
	appliedOnTwo(t, r, p)
	readyAll(r, p)
	for _, s := range p.starts {
		if err := r.mem.DropWarm(context.Background(), shop, s.Mark.Machine, []string{s.Mark.Key}); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range p.tasks {
		r.svc.TaskEnded(ended(task))
		r.svc.Wait()
	}
	got := told()
	if len(got) == 0 {
		t.Fatal("told nothing, want the end of Apply 9")
	}
	for _, e := range got {
		if e.Thread != "77" || e.Apply != 9 || e.Machines == 0 || e.Failed != e.Machines {
			t.Errorf("told %+v, want Apply 9 failed on each machine counted", e)
		}
	}
}
