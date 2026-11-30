package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func startLazy(t *testing.T, admit func(context.Context, domain.Task) error) *keepRig {
	t.Helper()
	k, _ := lazyRig(t)
	k.h.c.cfg.Admit = admit
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "where is the total computed?", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	return k
}

func TestALazyStartWhoseReadSetIsRefusedFailsWithTheReasonBeforeTheDeskStarts(t *testing.T) {
	why := "the submodules acme/app declares on its default branch could not be read from GitHub: connection refused"
	k := startLazy(t, func(context.Context, domain.Task) error { return &RefusedStart{Reason: why} })
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent, want none", len(k.link.starts))
	}
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != why {
		t.Fatalf("the task is %s with %q, want failed with the reason", got.State, got.Failure)
	}
}

func TestALazyStartWhoseCheckFailsOtherwiseIsHeldBack(t *testing.T) {
	k := startLazy(t, func(context.Context, domain.Task) error { return errors.New("busy") })
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent, want none", len(k.link.starts))
	}
	if got := k.load("t1").State; got != domain.Starting {
		t.Fatalf("the task is %s, want still starting", got)
	}
}
