package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type lostRig struct {
	pt     *portal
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
	k := &lostRig{pt: pt, prefix: prefix}
	k.id, k.svc, k.db, k.runner = startedWith(t, pt, build(t, dir, "cmd/runner"), dir, prefix)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, k.db, k.id, domain.Running))
	checkedOutBeside(t, k.db, k.id)
	return k
}

func (k *lostRig) desk() string { return k.prefix + "-" + string(k.id) + "-desk" }

func (k *lostRig) load(t *testing.T) domain.Task {
	t.Helper()
	got, err := k.db.Load(context.Background(), k.id)
	must(t, err)
	return got
}

// reached tells whether the portal reaches the task's session, which it does once it holds the runner's link.
func (k *lostRig) reached(t *testing.T) bool {
	req, err := http.NewRequest(http.MethodGet, "http://"+k.pt.addr+"/api/tasks/"+string(k.id)+"/screen", nil)
	must(t, err)
	req.Header.Set(userHeader, "Ana")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// runsOnAndRestarts waits for the portal to hold the runner's link and out a reconcile, then sees the task running and
// its next command start the Box again.
func (k *lostRig) runsOnAndRestarts(t *testing.T) {
	t.Helper()
	eventually(t, time.Minute, "the portal reaching the task's session", func() bool { return k.reached(t) })
	time.Sleep(5 * time.Second)
	if got := k.load(t); got.State != domain.Running {
		t.Fatalf("with its Box stopped the task is %s: %s, want running", got.State, got.Failure)
	}
	if _, errOut, code := deskShell(t, k.desk(), "true"); code != 0 || !strings.Contains(errOut, "Box restarted, earlier processes are gone") {
		t.Fatalf("the next command exited %d with %q, want the Box started again", code, errOut)
	}
}

func TestATaskWhoseBoxIsStoppedRunsOnAndItsNextCommandStartsTheBoxAgain(t *testing.T) {
	k := newLostRig(t)
	mustRun(t, "docker", "stop", wakeBox(t, k.desk()))
	k.runsOnAndRestarts(t)
}

func TestABoxThatExitedWhileTheRunnerWasDownLeavesItsTaskRunningWhenTheRunnerReturns(t *testing.T) {
	k := newLostRig(t)
	box := wakeBox(t, k.desk())
	k.runner.p.stop(t)
	mustRun(t, "docker", "stop", box)
	time.Sleep(5 * time.Second)
	if got := k.load(t); got.State != domain.Running {
		t.Fatalf("with its runner down the task is %s, want running until the runner returns", got.State)
	}
	k.runner.restart()
	k.runsOnAndRestarts(t)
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
	if n := len(remaining(t, k.prefix)["container"]); n != 4 {
		t.Fatalf("with the runner down the host has %d containers, want the task's four, it never had a Box", n)
	}
	k.runner.restart()
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, k.prefix)) == 0 })
}
