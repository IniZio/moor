package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A lazy task's reader checks its repository out before any Box exists, through the Box proxy whose policy holds the
// task's read set: a submodule the default branch declares is fetched, and one outside the read set is refused there.
func TestTheReaderCheckoutFetchesTheDeclaredSubmoduleAndRefusesOneOutsideTheReadSetWithNoBox(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir, "-repo-token", "ui-kit="+uiKitToken,
		"-installed", "example-org/ui-kit", "-installed", "example-org/secret-lib", "-submodule", "example-org/shop-app=../ui-kit.git")
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moorlr-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	created := watchCreates(t, prefix)
	src := startSubmodules(t, dir)
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.readSettings(appSettings(t, fakeURL, keyFile))}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	tasks := personTasks{db: db, svc: task.New(db, clock{}, standinTasks)}

	app := tasks.start(t, "example-org/shop-app")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, app, domain.Running))
	checkedOutBeside(t, db, app)
	workspace := prefix + "-" + string(app) + "-workspace"
	if got := strings.TrimSpace(mustRun(t, "docker", "run", "--rm", "-v", workspace+":/w:ro", "--entrypoint", "cat", image("desk"), "/w/shop-app/ui-kit/ui-kit.txt")); got != "from the ui kit" {
		t.Fatalf("the reader's work tree holds %q for the submodule", got)
	}
	if n := created.count("box"); n != 0 {
		t.Fatalf("%d Boxes were created for a task that ran no shell command", n)
	}
	_, err = tasks.svc.Cancel(context.Background(), app)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(app))) == 0 })

	lib := tasks.start(t, "example-org/shop-lib")
	eventually(t, 3*time.Minute, "the failed checkout's note", func() bool {
		return slices.ContainsFunc(taskNotes(t, db, lib), func(n string) bool {
			return strings.HasPrefix(n, domain.PhaseCheckoutFailed+": ") && strings.HasSuffix(n, ": "+secretLibRefusal(src.addr))
		})
	})
	if n := created.count("box"); n != 0 {
		t.Errorf("%d Boxes were created, though the refusal came from the reader", n)
	}
	_, err = tasks.svc.Cancel(context.Background(), lib)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(lib))) == 0 })
}
