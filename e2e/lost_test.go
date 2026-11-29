package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type lostRig struct {
	prefix string
	id     domain.TaskID
	svc    *task.Service
	db     *store.Store
	runner *machineRunner
}

func newLostRig(t *testing.T) *lostRig {
	t.Helper()
	dockerTest(t)
	dir := t.TempDir()
	prefix := "moore2e-" + randHex(t, 4)
	t.Cleanup(func() { leftBehind(t, prefix) })
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	k := &lostRig{prefix: prefix}
	k.id, k.svc, k.db, k.runner = startedWith(t, pt, build(t, dir, "cmd/runner"), dir, prefix)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, k.db, k.id, domain.Running))
	return k
}

func (k *lostRig) box() string { return k.prefix + "-" + string(k.id) + "-box" }

func (k *lostRig) load(t *testing.T) domain.Task {
	t.Helper()
	got, err := k.db.Load(context.Background(), k.id)
	must(t, err)
	return got
}

func (k *lostRig) failsWith(t *testing.T, reason string) {
	t.Helper()
	eventually(t, time.Minute, "the task failed with "+reason, func() bool {
		got := k.load(t)
		return got.State == domain.Failed && strings.Contains(got.Failure, reason)
	})
}

func TestATaskWhoseBoxIsStoppedFailsWithTheBoxExitCode(t *testing.T) {
	k := newLostRig(t)
	mustRun(t, "docker", "stop", k.box())
	k.failsWith(t, "the box container exited with code ")
}

func TestABoxThatExitedWhileTheRunnerWasDownFailsItsTaskWhenTheRunnerReturns(t *testing.T) {
	k := newLostRig(t)
	k.runner.p.stop(t)
	mustRun(t, "docker", "stop", k.box())
	time.Sleep(5 * time.Second)
	if got := k.load(t); got.State != domain.Running {
		t.Fatalf("with its runner down the task is %s, want running until the runner returns", got.State)
	}
	k.runner.restart()
	k.failsWith(t, "the box container exited with code ")
}

func TestACancelWhileTheRunnerIsDownEndsTheTaskAndTheReturningRunnerRemovesItsContainers(t *testing.T) {
	k := newLostRig(t)
	k.runner.p.stop(t)
	if _, err := k.svc.Cancel(context.Background(), k.id); err != nil {
		t.Fatal(err)
	}
	if got := k.load(t); got.State != domain.Cancelled {
		t.Fatalf("a cancel with the runner down left the task %s", got.State)
	}
	if n := len(remaining(t, k.prefix)["container"]); n != 5 {
		t.Fatalf("with the runner down the host has %d containers, want the task's five", n)
	}
	k.runner.restart()
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, k.prefix)) == 0 })
}
