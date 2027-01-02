package warm_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

// prepareTasks keeps the Prepare tasks the service starts. lose makes a start leave no task, as a portal that dies does.
type prepareTasks struct {
	mu     sync.Mutex
	tasks  []domain.Task
	starts []domain.PrepareStart
	lose   bool
	n      int
	// queued makes a start leave its task queued, as on a host with no free slot.
	queued bool
	gone   []domain.TaskID
}

func (p *prepareTasks) NextTaskID(context.Context) (domain.TaskID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return domain.TaskID(strconv.Itoa(p.n)), nil
}

func (p *prepareTasks) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.tasks, func(t domain.Task) bool { return t.ID == id })
	if i < 0 {
		return domain.Task{}, domain.ErrNotFound
	}
	return p.tasks[i], nil
}

func (p *prepareTasks) StartPrepare(_ context.Context, s domain.PrepareStart) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.lose {
		p.starts = append(p.starts, s)
		state := domain.Running
		if p.queued {
			state = domain.Queued
		}
		p.tasks = append(p.tasks, domain.Task{ID: s.ID, Repo: s.Repo, Commit: s.Commit, State: state, StartedBy: s.By, Prepare: &s.Mark})
	}
	return nil
}

func (p *prepareTasks) WithdrawPrepare(_ context.Context, id domain.TaskID) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.tasks, func(t domain.Task) bool { return t.ID == id && t.State.Live() })
	if i < 0 {
		return false, nil
	}
	p.tasks[i].State, p.gone = domain.Cancelled, append(p.gone, id)
	return true, nil
}

func (p *prepareTasks) end() domain.Task {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := &p.tasks[len(p.tasks)-1]
	t.State = domain.Done
	return *t
}

func prepareRig(t *testing.T) (*rig, *machines, *prepareTasks) {
	t.Helper()
	r, ms := repoRig(t, shop)
	p := &prepareTasks{}
	r.svc.PrepareWith(p)
	r.mem.Ran(shop, "m1", r.clock.Now())
	return r, ms, p
}

func (r *rig) pick() domain.WarmPick {
	defer r.svc.Wait()
	return r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
}

func (r *rig) step(t domain.Task, s domain.PrepareStep) domain.WarmRow {
	r.t.Helper()
	row, err := r.svc.Advance(context.Background(), t, s)
	if err != nil {
		r.t.Fatal(err)
	}
	return row
}

func TestATaskWithNoStateStartsOnePrepareTaskOnItsMachineAndPrepareNowOneOnTheOther(t *testing.T) {
	r, _, p := prepareRig(t)
	r.pick()
	r.pick()
	if q, err := r.buildNow(shop); err != nil || !slices.Equal(q.Busy, []string{"build-1"}) || !slices.Equal(q.Queued, []string{"build-2"}) {
		t.Fatalf("Prepare now while m1 prepares: %+v, %v", q, err)
	}
	if len(p.starts) != 2 || p.starts[0].By != warm.Preparer || p.starts[1].By != "Mia" {
		t.Fatalf("starts = %+v, want one for m1 and one Mia asked for on m2", p.starts)
	}
	want := domain.Prepare{Machine: "m1", Key: r.key(shop), Setup: "make setup"}
	if p.starts[0].Mark != want || p.starts[0].Commit != "c1" {
		t.Fatalf("the task is %+v, want the mark %+v", p.starts[0], want)
	}
}

func TestAStateIsOfferedOnceItsCheckWorked(t *testing.T) {
	r, _, p := prepareRig(t)
	r.pick()
	task := p.tasks[0]
	r.step(task, domain.PrepareStep{From: domain.WarmPreparing})
	r.step(task, domain.PrepareStep{From: domain.WarmSaving, State: domain.WarmState{Image: "img", Volume: "vol", BuiltAt: r.clock.Now()}})
	if ids, err := r.svc.Saves(context.Background(), "m1"); err != nil || !slices.Equal(ids, []domain.TaskID{task.ID}) {
		t.Errorf("unanswered saves = %v, %v", ids, err)
	}
	if got := r.pick(); got.Use != nil {
		t.Fatalf("a state was offered before its check: %+v", got.Use)
	}
	r.step(task, domain.PrepareStep{From: domain.WarmChecking})
	if got := r.pick(); got.Use == nil || got.Use.Image != "img" || got.Use.Task != task.ID {
		t.Fatalf("pick = %+v", got)
	}
}

func TestASetupLineChangedWhileAPrepareTaskRunsStartsTheNextOneWhenItEnds(t *testing.T) {
	r, _, p := prepareRig(t)
	r.pick()
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing, Failure: "the setup command failed", Output: "boom"})
	r.home.at[""] = warm.HomeRepo{Commit: "h2", Setup: "make setup-ci"}
	r.svc.Changed(shop)
	r.svc.Wait()
	if len(p.starts) != 1 {
		t.Fatalf("%d tasks while the first lives", len(p.starts))
	}
	ended := p.end()
	for range 2 {
		r.svc.TaskEnded(ended)
		r.svc.Wait()
	}
	if len(p.starts) != 2 || p.starts[1].Mark.Setup != "make setup-ci" {
		t.Fatalf("starts after it ended = %+v", p.starts)
	}
	r.svc.TaskEnded(p.end())
	r.svc.Wait()
	if rows := r.rows(shop, "m1"); len(p.starts) != 2 || len(rows) != 2 || rows[0].Phase != domain.WarmFailed {
		t.Errorf("a key that failed was prepared again: %d starts, rows %+v", len(p.starts), rows)
	}
}

func TestAClaimWhoseTaskWasNeverStoredIsMadeAgain(t *testing.T) {
	r, _, p := prepareRig(t)
	p.lose = true
	r.pick()
	p.lose = false
	for _, want := range []int{0, 1, 1} {
		if _, err := r.svc.Saves(context.Background(), "m1"); err != nil {
			t.Fatal(err)
		}
		r.svc.Wait()
		if len(p.starts) != want {
			t.Fatalf("%d starts, want %d", len(p.starts), want)
		}
		r.clock.Advance(2 * time.Minute)
	}
}

func TestNoPrepareTaskStartsForARevokedMachine(t *testing.T) {
	r, ms, p := prepareRig(t)
	ms.revoked = "m1"
	r.pick()
	if err := r.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rows := r.rows(shop, "m1"); len(p.starts) != 0 || len(rows) != 0 {
		t.Errorf("starts %+v, rows %+v for a machine that never takes a task again", p.starts, rows)
	}
}

func TestThePortalSettlesARunningPrepareTaskAfterPrepareTasksAreTurnedOff(t *testing.T) {
	r, _, p := prepareRig(t)
	r.pick()
	r.svc.SettleWith(p)
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing})
	if ids, err := r.svc.Saves(context.Background(), "m1"); err != nil || !slices.Equal(ids, []domain.TaskID{p.tasks[0].ID}) {
		t.Errorf("unanswered saves = %v, %v", ids, err)
	}
	r.svc.TaskEnded(p.end())
	r.svc.Wait()
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Phase != domain.WarmFailed {
		t.Errorf("rows after the task ended = %+v, want its state failed", rows)
	}
	r.home.at[""] = warm.HomeRepo{Commit: "h2", Setup: "make setup-ci"}
	if err := r.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rows := r.rows(shop, "m1"); len(p.starts) != 1 || len(rows) != 2 {
		t.Errorf("%d tasks, rows %+v, want a build of the new key and no task", len(p.starts), rows)
	}
}

func TestASweepRemovesWhatAPrepareTaskThatFailedMayHaveSaved(t *testing.T) {
	r, _, p := prepareRig(t)
	r.pick()
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing})
	r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmSaving, Failure: "its task ended before the state was ready"})
	rm := &removal{}
	r.tidy("m1", true, rm)
	if got := rm.askedKeys(); !slices.Contains(got, r.key(shop)) || len(r.rows(shop, "m1")) != 1 {
		t.Errorf("asked to remove %v, rows %+v, want the state gone and its failure kept", got, r.rows(shop, "m1"))
	}
}

func TestSetupThatRanInAnotherBoxImageMakesNoState(t *testing.T) {
	r, ms, p := prepareRig(t)
	r.pick()
	ms.box = "not told yet"
	if _, err := r.svc.Advance(context.Background(), p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing}); err == nil {
		t.Error("a machine that has not told its image moved the state on")
	}
	ms.box, ms.content = "box@sha256:1", "sha256:new"
	if row := r.step(p.tasks[0], domain.PrepareStep{From: domain.WarmPreparing}); row.Phase != domain.WarmFailed {
		t.Errorf("row = %+v", row)
	}
}
