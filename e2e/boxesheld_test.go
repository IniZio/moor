package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// boxesHeldRig is a portal whose saved task pair says boxes: 2, on one machine with three slots.
type boxesHeldRig struct {
	pt     *portal
	db     *store.Store
	svc    *task.Service
	prefix string
}

func newBoxesHeldRig(t *testing.T) *boxesHeldRig {
	t.Helper()
	dockerTest(t)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "pair.yaml"), []byte("name: pair\non:\n  workflow_dispatch:\nboxes: 2\nprompt: p\n"), 0o644))
	r := &boxesHeldRig{pt: &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}, prefix: "moorbh-" + randHex(t, 4)}
	r.pt.start(t)
	t.Cleanup(func() {
		if left := leftBehind(t, r.prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	api, appKey := fakeGitHub(t, dir)
	src := startSource(t, dir, gitKey)
	r.pt.saveSettings(t, src.settings(appSettings(api), ""), appSecrets(t, appKey), checkoutSecret)
	runnerBin, keyFile := build(t, dir, "cmd/runner"), filepath.Join(dir, "runner.key")
	mid := joined(t, r.pt, runnerBin, keyFile)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + r.pt.addr + "/runner/link", "-id", mid, "-key", keyFile, "-prefix", r.prefix, "-slots", "3"}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, r.pt, mid) == "linked" })
	db, err := store.Open(context.Background(), r.pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	r.db, r.svc = db, task.New(db, clock{}, standinTasks)
	return r
}

// start runs the saved task pair on the repository and gives the id of the task it started.
func (r *boxesHeldRig) start(t *testing.T) domain.TaskID {
	t.Helper()
	var got struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	r.pt.call(t, "POST", "/api/task-specs/pair/run", map[string]string{"input": "example-org/shop-web"}, &got)
	return domain.TaskID(got.Task.ID)
}

// staysQueued fails the test the moment task B leaves the queue within d.
func (r *boxesHeldRig) staysQueued(t *testing.T, b domain.TaskID, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		st, err := r.db.Load(context.Background(), b)
		must(t, err)
		if st.State != domain.Queued {
			t.Fatalf("task B is %s while task A runs, want queued: a task of boxes: 2 needs two free slots of three and A holds two", st.State)
		}
	}
}

// A task of a saved task that says boxes: 2 leaves the queue only when two slots of its machine are free and holds
// both until it ends: on a machine of three slots a second such task stays queued while the first runs, even while the
// first starts its Box named base, and runs once the first has ended.
func TestATaskOfASavedTaskThatSaysBoxesTwoWaitsForTwoFreeSlotsAndHoldsThemUntilItEnds(t *testing.T) {
	r := newBoxesHeldRig(t)
	var a, b domain.TaskID
	t.Cleanup(func() {
		for _, id := range []domain.TaskID{a, b} {
			if id != "" {
				_, _ = r.svc.Cancel(context.Background(), id)
			}
		}
		waitFor(2*time.Minute, func() bool { return len(remaining(t, r.prefix)) == 0 })
	})

	// Step 1: task A runs.
	a = r.start(t)
	eventually(t, 3*time.Minute, "task A running", taskIs(t, r.db, a, domain.Running))

	// Step 2: task B stays queued while A runs, over a few seconds, not once.
	b = r.start(t)
	r.staysQueued(t, b, 8*time.Second)

	// Step 3: A starts its Box named base, and the start succeeds.
	desk := r.prefix + "-" + string(a) + "-desk"
	got := playTools(t, desk, call("box_start", map[string]any{"name": "base"})+held, 1)
	wantText(t, "box_start base", got[0], `^base ready in `)
	if st, err := r.db.Load(context.Background(), b); err != nil || st.State != domain.Queued {
		t.Fatalf("task B is %s, %v after A started base, want queued", st.State, err)
	}

	// Step 4: A ends, then B starts.
	_, err := r.svc.Cancel(context.Background(), a)
	must(t, err)
	eventually(t, 3*time.Minute, "task B running once A ended", taskIs(t, r.db, b, domain.Running))
	if st, err := r.db.Load(context.Background(), a); err != nil || st.State == domain.Running {
		t.Errorf("task A is %s, %v, want ended", st.State, err)
	}
}
