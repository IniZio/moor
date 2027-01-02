package storetest

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func defaultHost(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	joined(t, s, "m2", "host-b")
	add(t, s, "m3", "tok-m3")
	wantDefault(t, s, "nothing", "")
	must(t, s.SetDefaultHost(ctx, "m1"))
	must(t, s.SetDefaultHost(ctx, "m2"))
	wantDefault(t, s, "a move", "m2")
	for _, id := range []domain.RunnerID{"m3", "nobody"} {
		if err := s.SetDefaultHost(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("default %s: %v, want not found", id, err)
		}
	}
	wantDefault(t, s, "refusals", "m2")
	must(t, s.RevokeMachine(ctx, "m1", at(100)))
	wantDefault(t, s, "another host's revoke", "m2")
	must(t, s.RevokeMachine(ctx, "m2", at(100)))
	wantDefault(t, s, "its revoke", "")
	if err := s.SetDefaultHost(ctx, "m2"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("default a revoked host: %v, want not found", err)
	}
	joined(t, s, "m4", "host-d")
	must(t, s.SetDefaultHost(ctx, "m4"))
	must(t, s.SetDefaultHost(ctx, ""))
	wantDefault(t, s, "a clear", "")
}

func wantDefault(t *testing.T, s MachineStore, after string, want domain.RunnerID) {
	t.Helper()
	ms, err := s.Machines(context.Background())
	must(t, err)
	n := 0
	for _, m := range ms {
		if m.Default {
			n++
		}
	}
	if got := domain.DefaultHost(ms); got != want || n > 1 {
		t.Errorf("after %s the default is %q of %d, want %q", after, got, n, want)
	}
}

func taskHost(t *testing.T, s MachineStore) {
	ctx := context.Background()
	task := onMachine("t1", domain.Running, "m1", 1)
	task.Host = "m1"
	_, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)})
	must(t, err)
	if on, err := s.TasksOn(ctx, "m1"); err != nil || len(on) != 1 || on[0].Host != "m1" {
		t.Errorf("the task reads %+v, %v, want it to ask for m1", on, err)
	}
}
