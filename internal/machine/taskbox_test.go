package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// withLines gives the Box moor made for id its own lines, as its starter saves them.
func (k *keepRig) withLines(id domain.TaskID) {
	k.t.Helper()
	k.h.c.cfg.Boxes = k.mem
	if _, err := k.mem.SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: domain.BoxSpecFile(id), Text: "permissions:\n  hosts: [docs.example.org]\n", By: "ann", At: k.clock.Now()}); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) hasLines(id domain.TaskID) bool {
	k.t.Helper()
	_, err := k.mem.LatestTaskSpec(context.Background(), domain.BoxSpecFile(id))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		k.t.Fatal(err)
	}
	return err == nil
}

func TestATaskBoxsLinesStayWhileItsBoxSleepsAndGoWhenTheBoxIsReleased(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.withLines("t1")
	k.end("t1")
	k.reconcile()
	k.wantAsleep("t1")
	if !k.hasLines("t1") {
		t.Fatal("the lines of t1's Box went when its Box only slept")
	}
	k.clock.Advance(window)
	k.reconcile()
	if len(k.link.rels) != 1 || k.hasLines("t1") {
		t.Fatalf("released %v, lines kept %v, want the Box released and its lines gone", k.link.rels, k.hasLines("t1"))
	}
	k.reconcile()
}

func TestACancelledTasksBoxLinesGoWithItsContainers(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.withLines("t1")
	if _, err := k.svc.Cancel(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	if k.link.count(wire.KindTaskStop) != 1 || k.hasLines("t1") {
		t.Fatalf("stops %d, lines kept %v, want the task stopped and its lines gone", k.link.count(wire.KindTaskStop), k.hasLines("t1"))
	}
}
