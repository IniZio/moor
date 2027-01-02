package warm_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

var docs = domain.Repo{Host: "github.com", Path: "example-org/docs"}

// threeRepos is a host where shop ran last, docs an hour and api two days before, and a service that starts Prepare tasks.
func threeRepos(t *testing.T) (*rig, *machines, *prepareTasks) {
	t.Helper()
	r, ms := repoRig(t, api, docs, shop)
	p := &prepareTasks{}
	r.svc.PrepareWith(p)
	r.forge.heads[docs] = domain.WarmHead{Branch: "main", Commit: "d1"}
	now := r.clock.Now()
	r.mem.Ran(api, "m1", now.Add(-48*time.Hour))
	r.mem.Ran(docs, "m1", now.Add(-time.Hour))
	r.mem.Ran(shop, "m1", now)
	return r, ms, p
}

func (r *rig) sweep() {
	r.t.Helper()
	if err := r.svc.Sweep(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	r.svc.Wait()
}

func (p *prepareTasks) repos() []domain.Repo {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []domain.Repo
	for _, s := range p.starts {
		out = append(out, s.Repo)
	}
	return out
}

func (p *prepareTasks) move(i int, to domain.State) domain.Task {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tasks[i].State = to
	return p.tasks[i]
}

func TestANewBoxImagePreparesOneRepositoryAtATimeOnAHostTheLastUsedFirst(t *testing.T) {
	r, _, p := threeRepos(t)
	r.sweep()
	r.sweep()
	for i, want := range []domain.Repo{shop, docs, api} {
		if got := p.repos(); len(got) != i+1 || got[i] != want {
			t.Fatalf("after %d ended, the Prepares started are %v, want %s as the next and last", i, got, want)
		}
		r.svc.TaskEnded(p.move(i, domain.Done))
		r.svc.Wait()
	}
	if got := p.repos(); len(got) != 3 {
		t.Errorf("starts %v, want each repository once", got)
	}
}

func TestSweepsAtTheSameTimeStartOnePrepareOnAHost(t *testing.T) {
	r, _, p := threeRepos(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = r.svc.Sweep(context.Background()) })
	}
	wg.Wait()
	r.svc.Wait()
	if got := p.repos(); len(got) != 1 {
		t.Errorf("starts %v, want one", got)
	}
}

func TestAPrepareAPersonAsksForStartsBesideTheOneMoorStarted(t *testing.T) {
	r, _, p := threeRepos(t)
	r.sweep()
	if q, err := r.buildNow(api); err != nil || !slices.Equal(q.Queued, []string{"build-1", "build-2"}) {
		t.Fatalf("Prepare now while another repository prepares: %+v, %v", q, err)
	}
	if got := p.repos(); !slices.Equal(got, []domain.Repo{shop, api, api}) {
		t.Fatalf("starts %v, want moor's and then the two the person asked for", got)
	}
	r.svc.TaskEnded(p.move(0, domain.Done))
	r.svc.Wait()
	if got := p.repos(); len(got) != 3 {
		t.Errorf("starts %v, want docs to wait while the person's Prepare works on the host", got)
	}
}

func TestAWaitingPrepareTakesTheNewestBoxImage(t *testing.T) {
	r, ms, p := threeRepos(t)
	r.sweep()
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing})
	ms.content, r.box = "sha256:new", "sha256:new"
	r.sweep()
	if got := p.repos(); len(got) != 1 || len(p.gone) != 0 {
		t.Fatalf("starts %v, withdrawn %v, want the one that saves left to end", got, p.gone)
	}
	for i, want := range []domain.Repo{shop, docs, api} {
		r.svc.TaskEnded(p.move(i, domain.Done))
		r.svc.Wait()
		if got := p.starts; len(got) != i+2 || got[i+1].Repo != want || got[i+1].Mark.Key != r.key(want) {
			t.Fatalf("starts %+v, want %s next, made for the new image", got, want)
		}
	}
}

func TestANewBoxImageWithdrawsAPrepareWhoseSetupHasNotEnded(t *testing.T) {
	for _, queued := range []bool{true, false} {
		r, ms, p := threeRepos(t)
		p.queued = queued
		r.sweep()
		old := p.starts[0]
		ms.content, r.box = "sha256:new", "sha256:new"
		r.sweep()
		if !slices.Equal(p.gone, []domain.TaskID{old.ID}) || len(p.starts) != 2 || p.starts[1].Repo != shop || p.starts[1].Mark.Key != r.key(shop) {
			t.Fatalf("queued %v: withdrawn %v, starts %+v, want shop's first one withdrawn and one for the new image in its place", queued, p.gone, p.starts)
		}
		if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Key != r.key(shop) {
			t.Errorf("queued %v: rows %v, want nothing left of the old image", queued, phases(rows))
		}
	}
}

func TestAPersonsPrepareStaysWhenTheBoxImageChanges(t *testing.T) {
	r, ms, p := threeRepos(t)
	p.queued = true
	if _, err := r.buildNow(shop); err != nil {
		t.Fatal(err)
	}
	ms.content = "sha256:new"
	r.sweep()
	if len(p.gone) != 0 {
		t.Errorf("withdrawn %v, want none of a person's", p.gone)
	}
}

func TestAPrepareThatWaitsForAPersonLetsTheNextRepositoryStart(t *testing.T) {
	r, _, p := threeRepos(t)
	r.sweep()
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing, Failure: "the setup command failed"})
	r.svc.TaskEnded(p.move(0, domain.Waiting))
	r.svc.Wait()
	if got := p.repos(); !slices.Equal(got, []domain.Repo{shop, docs}) {
		t.Errorf("starts %v, want docs once shop's only waits for an answer", got)
	}
}

func TestAWaitingPrepareIsNotGivenToTheHostAsABuildNorTidiedAway(t *testing.T) {
	r, _, _ := threeRepos(t)
	r.sweep()
	if b, ok, err := r.svc.Next(context.Background(), "m1"); ok || err != nil {
		t.Errorf("the host was given the build %+v, %v", b, err)
	}
	r.tidy("m1", true, &removal{})
	if rows := r.rows(api, "m1"); len(rows) != 1 || rows[0].Phase != domain.WarmQueued {
		t.Errorf("api, last used two days ago, has %v, want it still waiting", phases(rows))
	}
}

var _ warm.Tasks = (*prepareTasks)(nil)
