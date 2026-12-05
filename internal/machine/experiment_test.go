package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func TestAFirstStartRunsTheTasksArmAndItsLockRecordsIt(t *testing.T) {
	k := newKeepRig(t)
	svc := task.New(k.mem, k.clock, task.Config{Harnesses: func(context.Context) (domain.Harnesses, error) {
		return func(domain.TaskID) (string, map[string]string) { return "grok", map[string]string{"launcher": "grok"} }, nil
	}})
	var locked domain.Lock
	k.h.c.cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) {
		locked = l
		return &l, nil
	}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.proto = wire.Proto
	ctx := context.Background()
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 || k.link.starts[0].Harness != "grok" || locked.Experiments["launcher"] != "grok" {
		t.Fatalf("starts %+v, lock experiments %v, want grok in both", k.link.starts, locked.Experiments)
	}
}
