package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A thread's desk lists task_name and task_done, names a task and finishes it, and its session runs on as it did.
func TestAThreadsDeskNamesATaskAndFinishesItWithoutMovingTheSession(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir)
	pt := &portal{bin: build(t, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, "cmd/runner")
	prefix := "moornm-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, mintedToken)
	pt.start(t)
	pt.saveSettings(t, src.settings(appSettings(fakeURL), "github"), appSecrets(t, keyFile))
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = task.New(db, clock{}, standinTasks).StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Look around", By: "Mia", InThread: true})
	must(t, err)
	eventually(t, 3*time.Minute, "the thread's task running", taskIs(t, db, id, domain.Running))

	at, token := mcpEndpoint(pt, id), taskToken(t, id)
	if got := callTool(t, at, token, "task_name", map[string]any{"title": "Look around", "ask": "see the shop"}); got != "task 1, Look around: open\n" {
		t.Errorf("task_name says %q", got)
	}
	if got := callTool(t, at, token, "task_done", map[string]any{"number": 1, "result": "looked around"}); got != "task 1, Look around: done\n" {
		t.Errorf("task_done says %q", got)
	}
	if named, err := db.NamedTasks(context.Background(), id); err != nil || len(named) != 1 || !named[0].Done() || named[0].Result != "looked around" {
		t.Errorf("stored %+v, %v; want task 1 done with its result", named, err)
	}
	if !taskIs(t, db, id, domain.Running)() {
		t.Error("the session moved off running")
	}
	removeKept(t, prefix)
}
