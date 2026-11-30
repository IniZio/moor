package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// startWithSetup claims t1 and starts it with setup as the setup line's source.
func startWithSetup(t *testing.T, setup func(context.Context, domain.Task) (string, error)) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Setup = setup
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	return k
}

func TestAStartItsSetupRefusesFailsTheTaskWithTheReasonAndSendsNothing(t *testing.T) {
	reason := "The pinned skill lint from github.com/example-org/skills at 3f2a1b0 is not placed: example-org/skills is not in the settings' allowed repositories."
	k := startWithSetup(t, func(context.Context, domain.Task) (string, error) {
		return "", &RefusedStart{Reason: reason}
	})
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent to the runner, want none", len(k.link.starts))
	}
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != reason {
		t.Fatalf("the task is %s with %q, want failed with the reason", got.State, got.Failure)
	}
}

func TestAStartWhoseSetupCannotBeReadIsHeldBack(t *testing.T) {
	k := startWithSetup(t, func(context.Context, domain.Task) (string, error) { return "", errors.New("home not fetched") })
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent, want none", len(k.link.starts))
	}
	if got := k.load("t1").State; got == domain.Failed {
		t.Fatal("a setup line not read yet failed the task")
	}
}
