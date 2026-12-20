package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// heldRig starts a person's task on a runner of proto, with a line typed while it was queued.
func heldRig(t *testing.T, proto int, typedAtOnce bool) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.slots, k.h.proto = 1, proto
	k.link.typedAtOnce = typedAtOnce
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	d := domain.MessageData{Role: domain.RolePerson, By: "ann", Text: "skip the legacy package", Source: domain.SourceTyped, ID: "line-a", Held: domain.HeldStart}
	if _, err := k.svc.RecordMessage(ctx, "t1", d); err != nil {
		t.Fatal(err)
	}
	if err := k.h.place(ctx); err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	return k
}

func TestTheStartCarriesTheLinesTypedWhileTheTaskWasQueued(t *testing.T) {
	k := heldRig(t, wire.Proto, false)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts", len(k.link.starts))
	}
	want := []wire.HeldLine{{ID: "line-a", Text: "skip the legacy package"}}
	if got := k.link.starts[0].Held; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("the start held %+v, want %+v", got, want)
	}
	if len(k.link.sends) != 1 || k.link.sends[0].ID != "line-a" {
		t.Fatalf("once up, the runner was sent %+v, want the held line again by its id", k.link.sends)
	}
	if held := domain.HeldLines(k.mem.Events("t1")); len(held) != 1 {
		t.Fatalf("the line is out before the runner said so: %+v", held)
	}
}

func TestARunnerBeforeHeldLinesGetsTheLineOnceUpAndItIsNotedOut(t *testing.T) {
	k := heldRig(t, wire.ProtoBoxShell, false)
	if got := k.link.starts[0].Held; len(got) != 0 {
		t.Fatalf("an older runner's start held %+v", got)
	}
	if len(k.link.sends) != 1 || k.link.sends[0].ID != "" || k.link.sends[0].Text != "skip the legacy package" {
		t.Fatalf("sent %+v, want the line with no id", k.link.sends)
	}
	if held := domain.HeldLines(k.mem.Events("t1")); len(held) != 0 {
		t.Fatalf("still held: %+v", held)
	}
}

func TestAHeldLineTheRunnerTypesAtOnceIsNotedOut(t *testing.T) {
	k := heldRig(t, wire.Proto, true)
	if len(k.link.sends) != 1 || k.link.sends[0].ID != "line-a" {
		t.Fatalf("sent %+v, want the held line by its id", k.link.sends)
	}
	if held := domain.HeldLines(k.mem.Events("t1")); len(held) != 0 {
		t.Fatalf("the runner typed it, yet it is still held: %+v", held)
	}
}
