package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func (s readStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	on, _ := s.TasksOn(ctx, id)
	return domain.Machine{ID: id, Running: len(on)}, nil
}

func (s readStore) WaitingTasks(_ context.Context, limit int) ([]domain.TaskID, error) {
	var ids []domain.TaskID
	for _, t := range s.mem.Tasks() {
		if t.State == domain.Waiting && len(ids) < limit {
			ids = append(ids, t.ID)
		}
	}
	return ids, nil
}

func (l *fakeLink) started(id domain.TaskID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.starts {
		if s.Task == string(id) {
			return true
		}
	}
	return false
}

func TestAReopenedTaskFreesItsSlotWhenTheAgentsTurnEnds(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots = 1
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	k.taskOn("t1")
	if _, err := k.svc.Publish(ctx, "t1", task.PublishInput{Line: "ok", EntryURL: "https://pages.example/1", Digest: "d1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Steer(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t2", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	session := func(state string) {
		k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: state})
		if err := k.h.place(ctx); err != nil {
			t.Fatal(err)
		}
		k.h.wg.Wait()
	}
	session("working")
	if k.load("t1").State != domain.Running || k.link.started("t2") {
		t.Fatalf("while the agent works: t1 %s, t2 started %v", k.load("t1").State, k.link.started("t2"))
	}
	session("done")
	if k.load("t1").State != domain.Done || !k.link.started("t2") {
		t.Fatalf("after the turn: t1 %s, t2 started %v, want t1 done and its slot given to t2", k.load("t1").State, k.link.started("t2"))
	}
}
