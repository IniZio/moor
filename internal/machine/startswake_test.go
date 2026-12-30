package machine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// A task that waited for the tasks it started and gets its slot back is told how they ended only once its Box is awake.
func TestAWaitForStartedTasksWakesTheBoxBeforeTheLine(t *testing.T) {
	k, ended := startsRig(t)
	k.h.proto = wire.ProtoBoxSleep
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxReady}); err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	if got := k.link.boxState("t1"); got != "paused" {
		t.Fatalf("the waiting task's Box is %s, want it asleep", got)
	}
	*ended = true
	k.placeOnce()
	k.link.mu.Lock()
	start, send := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindTermSend)
	k.link.mu.Unlock()
	if start < 0 || send < 0 || start > send {
		t.Fatalf("box.start at %d and the line at %d of the ops, want the wake first", start, send)
	}
	if got := k.sentTexts(); len(got) != 1 || !strings.HasPrefix(got[0], domain.StartsEndedPrefix) {
		t.Fatalf("typed %q, want the one line of how its started tasks ended", got)
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" || k.link.boxState("t1") != "running" {
		t.Fatalf("Box rows %q with the Box %s, want it awake and ready", got, k.link.boxState("t1"))
	}
}

// asleepUnderASlot is a running task whose row says its Box sleeps and whose runner lists it paused: a wake the tick did
// not make before a line is owed.
func asleepUnderASlot(t *testing.T) *keepRig {
	t.Helper()
	k := boxRig(t, wire.ProtoBoxSleep)
	k.link.typedAtOnce = true
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxAsleep}); err != nil {
		t.Fatal(err)
	}
	k.link.parts["t1"][1].State = "paused"
	return k
}

func (k *keepRig) wantWakeBeforeLine(what string) {
	k.t.Helper()
	k.link.mu.Lock()
	start, send := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindTermSend)
	k.link.mu.Unlock()
	if start < 0 || send < 0 || start > send {
		k.t.Fatalf("box.start at %d and %s at %d of the ops, want the wake first", start, what, send)
	}
}

func TestAHeldLineOwedToATaskWaitsForItsWake(t *testing.T) {
	k := asleepUnderASlot(t)
	d := domain.MessageData{Role: domain.RolePerson, By: "ann", Text: "and the header", Source: domain.SourceTyped, ID: "line-header", Held: domain.HeldScreen}
	if _, err := k.svc.RecordMessage(context.Background(), "t1", d); err != nil {
		t.Fatal(err)
	}
	k.h.retypeWakeLines(context.Background())
	k.wantWakeBeforeLine("the held line")
}

func TestACommandsEndOwedToATaskWaitsForItsWake(t *testing.T) {
	k := asleepUnderASlot(t)
	ctx := context.Background()
	if _, err := k.svc.Asked(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}); err != nil {
		t.Fatal(err)
	}
	for _, l := range []wire.TaskWatchLine{execLine("t1", wire.ExecRunning, 0), execLine("t1", wire.ExecEnded, 1)} {
		k.h.line(ctx, l)
	}
	k.wantWakeBeforeLine("the command's end")
}
