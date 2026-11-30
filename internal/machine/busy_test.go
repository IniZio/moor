package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func TestAStartARunnerRefusesAsBusyStaysStartingAndIsSentAgainOnTheNextTick(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots = 1
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.link.startErr = &wire.Error{Code: wire.CodeBusy, Msg: "this machine is restarting for an update"}
	if err := k.h.place(ctx); err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	if got := k.load("t1"); got.State != domain.Starting || got.Failure != "" {
		t.Fatalf("after a busy answer the task is %s with %q, want it still starting", got.State, got.Failure)
	}
	k.link.startErr = nil
	k.reconcile()
	k.h.wg.Wait()
	if got, n := k.load("t1"), k.link.count(wire.KindTaskStart); got.State != domain.Running || n != 2 {
		t.Fatalf("the task is %s after %d starts, want it running after the second", got.State, n)
	}
}
