package machine

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// A person's line to a done task whose Box sleeps carries the task on, and reaches its agent only once the Box is awake.
func TestALineThatCarriesADoneTaskOnWaitsForItsWake(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.link.typedAtOnce = true
	k.end("t1")
	k.reconcile()
	if got := k.link.boxState("t1"); got != "paused" {
		t.Fatalf("the done task's Box is %s, want it asleep", got)
	}
	ctx := context.Background()
	d := domain.MessageData{Role: domain.RolePerson, By: "ann", Text: "run it again", Source: domain.SourceTyped, ID: "line-again", Held: domain.HeldStart}
	if _, err := k.svc.RecordMessage(ctx, "t1", d); err != nil {
		t.Fatal(err)
	}
	if got := k.load("t1").State; got != domain.Running {
		t.Fatalf("the task is %s after the line, want it carried on", got)
	}
	k.h.retypeWakeLines(ctx)
	k.wantWakeBeforeLine("the line")
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" || k.link.boxState("t1") != "running" {
		t.Fatalf("Box rows %q with the Box %s, want it awake and ready", got, k.link.boxState("t1"))
	}
	if got := k.sentTexts(); !slices.Equal(got, []string{"run it again"}) {
		t.Fatalf("typed %q, want the person's line once", got)
	}
}

// A held line handed to a task whose Box sleeps waits for the sweep, which wakes the Box and types the lines in order.
func TestAHeldLineHandedWhileTheBoxSleepsWaitsForTheSweep(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.link.typedAtOnce = true
	k.end("t1")
	k.reconcile()
	k.h.c.mu.Lock()
	k.h.c.links[k.h.id] = k.h
	k.h.c.mu.Unlock()
	ctx := context.Background()
	for _, l := range []domain.MessageData{
		{Role: domain.RolePerson, By: "ann", Text: "run it again", Source: domain.SourceTyped, ID: "line-1", Held: domain.HeldStart},
		{Role: domain.RolePerson, By: "kai", Text: "and the tests", Source: domain.SourceTyped, ID: "line-2", Held: domain.HeldScreen},
	} {
		if _, err := k.svc.RecordMessage(ctx, "t1", l); err != nil {
			t.Fatal(err)
		}
		if _, err := k.h.c.TypeHeld(ctx, "t1", l.Text, l.ID); err != nil {
			t.Fatal(err)
		}
		if got := k.sentTexts(); len(got) != 0 {
			t.Fatalf("typed %q while the Box sleeps, want the lines left to the sweep", got)
		}
	}
	k.h.retypeWakeLines(ctx)
	k.wantWakeBeforeLine("the first line")
	if got := k.sentTexts(); !slices.Equal(got, []string{"run it again", "and the tests"}) {
		t.Fatalf("typed %q, want both lines in the order they were sent", got)
	}
}
