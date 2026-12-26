package machine

import (
	"context"
	"slices"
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

// lateLine types a line held while t1 started after the start that carries held lines went, with the runner typing it at
// once or holding it. It says what the line waits for and whether it is still held.
func lateLine(t *testing.T, atOnce bool) (string, bool) {
	t.Helper()
	k := heldRig(t, wire.Proto, false)
	ctx := context.Background()
	d := domain.MessageData{Role: domain.RolePerson, By: "ann", Text: "also run the linter", Source: domain.SourceTyped, ID: "line-b", Held: domain.HeldStart}
	if _, err := k.svc.RecordMessage(ctx, "t1", d); err != nil {
		t.Fatal(err)
	}
	k.link.typedAtOnce = atOnce
	k.h.c.mu.Lock()
	k.h.c.links[k.h.id] = k.h
	k.h.c.mu.Unlock()
	waits, err := k.h.c.TypeHeld(ctx, "t1", d.Text, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	held := domain.HeldLines(k.mem.Events("t1"))
	return waits, slices.ContainsFunc(held, func(l domain.HeldLine) bool { return l.ID == "line-b" })
}

// A line held while the task started can reach the runner after the start that carries held lines went: the replica
// types it, and notes it out itself when the runner typed it at once, as the runner notes only the lines it held.
func TestALateHeldLineIsNotedOutOnlyWhenTheRunnerTypedItAtOnce(t *testing.T) {
	if waits, still := lateLine(t, true); waits != "" || still {
		t.Errorf("typed at once: waits %q, still held %v, want the line out", waits, still)
	}
	if waits, still := lateLine(t, false); waits != domain.HeldStart || !still {
		t.Errorf("held by the runner: waits %q, still held %v, want it held until the runner types it", waits, still)
	}
}

func TestTheHolderTypesAHeldMentionAReplicaLeft(t *testing.T) {
	k := heldRig(t, wire.Proto, true)
	ctx := context.Background()
	c := domain.PullComment{ID: 7, Author: "kai", Surface: "GitHub", Text: "add a test", URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-7"}
	d := c.Heard("github")
	d.Held = domain.HeldScreen
	if _, err := k.svc.RecordMessage(ctx, "t1", d); err != nil {
		t.Fatal(err)
	}
	sent := len(k.link.sends)
	k.h.retypeWakeLines(ctx)
	k.h.retypeWakeLines(ctx)
	var typed []wire.TermSend
	for _, s := range k.link.sends[sent:] {
		if s.ID == "github-comment-7" {
			typed = append(typed, s)
		}
	}
	if len(typed) != 1 || typed[0].Text != d.Line() {
		t.Fatalf("two ticks sent the mention %+v, want it once as %q", typed, d.Line())
	}
	if held := domain.HeldLines(k.mem.Events("t1")); len(held) != 0 {
		t.Errorf("the runner typed it, yet it is still held: %+v", held)
	}
}
