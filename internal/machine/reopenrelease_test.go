package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// A message that reaches a done task after its keep window ended, but before the machine removed its containers, puts
// the task back in the queue. Its next start must not land on those containers, whose session would get the restart
// line in place of the task's prompt: the machine removes them first, and starts the task once the runner no longer
// lists them.
func TestAMessageAfterTheKeepWindowBeforeTheReleaseStartsTheTaskOnlyOnceItsOldContainersAreGone(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots, k.h.proto = 2, wire.Proto
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.taskOn("t1")
	k.end("t1")
	k.reconcile()
	k.clock.Advance(window)
	line := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "go on", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart}
	if _, err := k.svc.Reopen(context.Background(), "t1", line); err != nil {
		t.Fatalf("the message after the window: %v", err)
	}
	k.placeOnce()
	if k.link.started("t1") {
		t.Fatal("the task started again while the runner still lists its old containers")
	}
	k.reconcile()
	if n := k.link.count(wire.KindTaskStop); n != 1 {
		t.Fatalf("%d stops of the old containers, want one", n)
	}
	k.placeOnce()
	if k.link.started("t1") {
		t.Fatal("the task started again before the runner took its old containers down")
	}
	k.link.held = nil
	k.reconcile()
	k.placeOnce()
	if !k.link.started("t1") {
		t.Fatal("the task did not start once its old containers were gone")
	}
}
