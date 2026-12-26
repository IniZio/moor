package machine

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// reopenedRig is a task that ran on r1 with a person's line, ended, and was reopened by a message after its containers
// went: its old containers are gone, and it waits in the queue on a runner that speaks proto.
func reopenedRig(t *testing.T, proto int) *keepRig {
	t.Helper()
	ctx := context.Background()
	k := newKeepRig(t)
	k.h.slots, k.h.proto = 2, proto
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.taskOn("t1")
	said := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "also add a test", Source: domain.SourceTyped}
	if _, err := k.svc.RecordMessage(ctx, "t1", said); err != nil {
		t.Fatal(err)
	}
	k.end("t1")
	k.reconcile()
	k.clock.Advance(window)
	line := domain.MessageData{Role: domain.RolePerson, By: "lee", Text: "go on", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart}
	if _, err := k.svc.Reopen(ctx, "t1", line); err != nil {
		t.Fatalf("the message after the window: %v", err)
	}
	k.reconcile()
	k.link.held = nil
	k.reconcile()
	return k
}

// A task started again after it ended carries the written summary of its conversation in its start, which holds the line
// that reopened it as a held line and not in the summary.
func TestAReopenedTasksStartCarriesTheSummaryOfItsConversation(t *testing.T) {
	k := reopenedRig(t, wire.Proto)
	k.placeOnce()
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want the reopened task's one", len(k.link.starts))
	}
	s := k.link.starts[0]
	if !strings.Contains(s.Handover, "mia wrote\n\n> also add a test") || !strings.Contains(s.Handover, "run 1 ended: done") {
		t.Errorf("the start's summary is:\n%s", s.Handover)
	}
	if strings.Contains(s.Handover, "go on") || len(s.Held) != 1 || s.Held[0].Text != "go on" {
		t.Errorf("the line that reopened the task is %+v and in the summary %v, want it held for the start alone", s.Held, strings.Contains(s.Handover, "go on"))
	}
}

func TestATasksFirstStartCarriesNoSummary(t *testing.T) {
	if got := startOn(t, wire.Proto).Handover; got != "" {
		t.Fatalf("a first start carries the summary %q", got)
	}
}

// A runner before the summary would start the reopened task on its prompt alone and the page would say the agent read the
// conversation. The task waits for a runner that reads the summary, with the note that says why, and starts once it is.
func TestAReopenedTaskWaitsForARunnerThatReadsTheSummaryAndIsNeverStartedWithoutOne(t *testing.T) {
	k := reopenedRig(t, wire.ProtoHeldLines)
	k.placeOnce()
	k.placeOnce()
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent to a runner that cannot read the summary: %+v", len(k.link.starts), k.link.starts)
	}
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("the task is %s on the old runner, want queued", got.State)
	}
	if n := k.notes("t1", domain.PhaseQueuedForRunner); n != 1 {
		t.Fatalf("%d notes say why it waits, want one: %+v", n, k.mem.Events("t1"))
	}
	k.h.proto = wire.Proto
	k.placeOnce()
	if len(k.link.starts) != 1 || k.link.starts[0].Handover == "" {
		t.Fatalf("on the newer runner the starts are %+v, want one with the summary", k.link.starts)
	}
}
