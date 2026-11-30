package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// A tick reads the tasks still starting, then launches them. A start that failed in between must not be sent again.
func TestALaunchFromASnapshotTakenBeforeTheStartFailedSendsNoSecondStart(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	snap, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.PartFailed, Run: snap.Task.Run, Runner: "r1", Text: "set up: exit 4"}); err != nil {
		t.Fatal(err)
	}
	k.h.launch(ctx, snap.Task)
	k.h.wg.Wait()
	if len(k.link.starts) != 0 {
		t.Fatalf("%d starts sent for a task that failed, want none", len(k.link.starts))
	}
}
