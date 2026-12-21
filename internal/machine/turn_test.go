package machine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func (s readStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	on, _ := s.TasksOn(ctx, id)
	return domain.Machine{ID: id, Name: s.name, Running: len(on)}, nil
}

func (s readStore) WaitingTasks(_ context.Context, limit int) ([]domain.TaskID, error) {
	var ids []domain.TaskID
	for _, t := range s.mem.Tasks() {
		if t.State == domain.Queued && len(ids) < limit {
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

// reopen types into a done task and has its agent start a turn on it, which reopens the task.
func (k *keepRig) reopen(id domain.TaskID) {
	k.t.Helper()
	ctx := context.Background()
	if _, err := k.svc.Steer(ctx, id); err != nil {
		k.t.Fatal(err)
	}
	k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: string(id), Run: k.load(id).Run}, Part: wire.SessionPart, State: wire.SessionWorking})
}

func TestKeysThatStartNoTurnLeaveADoneTaskDone(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	k.taskOn("t1")
	if _, err := k.svc.Publish(ctx, "t1", task.PublishInput{Line: "ok", EntryURL: "https://pages.example/1", Digest: "d1"}); err != nil {
		t.Fatal(err)
	}
	k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: wire.SessionDone, Turn: 1})
	if _, err := k.svc.Steer(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if got := k.load("t1").State; got != domain.Done {
		t.Fatalf("after a slash command the agent runs no turn, and the task is %s, want done", got)
	}
}

func TestAReopenedTaskHoldsItsSlotFromTheAgentsTurnUntilItEnds(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots = 1
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	session := func(state string, turn int64) {
		k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: state, Turn: turn})
		if err := k.h.place(ctx); err != nil {
			t.Fatal(err)
		}
		k.h.wg.Wait()
	}
	k.taskOn("t1")
	if _, err := k.svc.Publish(ctx, "t1", task.PublishInput{Line: "ok", EntryURL: "https://pages.example/1", Digest: "d1"}); err != nil {
		t.Fatal(err)
	}
	session(wire.SessionDone, 1)
	if _, err := k.svc.Steer(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	session(wire.SessionWorking, 1)
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t2", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	held := func(what string) {
		if k.load("t1").State != domain.Running || k.link.started("t2") {
			t.Fatalf("%s: t1 %s, t2 started %v, want t1 running on the slot", what, k.load("t1").State, k.link.started("t2"))
		}
	}
	held("the agent working")
	session(wire.SessionDone, 1)
	held("the turn end from before the steer again")
	session(wire.SessionDone, 2)
	if k.load("t1").State != domain.Done || !k.link.started("t2") {
		t.Fatalf("after the turn: t1 %s, t2 started %v, want t1 done and its slot given to t2", k.load("t1").State, k.link.started("t2"))
	}
}

func TestATurnThatEndsInAnErrorIsNotedWithItsReason(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.taskOn("t1")
	stall := "Connection stalled: Check your network and send again."
	k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: wire.SessionError, Turn: 1, Text: stall})
	var notes []string
	for _, r := range k.mem.Events("t1") {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			notes = append(notes, n.Text)
		}
	}
	want := domain.NoteText(domain.PhaseTurn, "1, "+stall)
	for _, n := range notes {
		if n == want {
			return
		}
	}
	t.Fatalf("notes %q, want %q", notes, want)
}
