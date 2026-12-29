package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// waitRig is a portal whose saved task check lists map, on one machine with one slot.
type waitRig struct {
	pt      *portal
	db      *store.Store
	svc     *task.Service
	prefix  string
	machine domain.RunnerID
}

func newWaitRig(t *testing.T) *waitRig {
	t.Helper()
	dockerTest(t)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	for name, text := range map[string]string{
		"tasks/starter.yaml": "name: check\non:\n  workflow_dispatch:\npermissions:\n  tasks: [map]\nprompt: p\n",
		"tasks/map.yaml":     "name: map\non:\n  workflow_dispatch:\nprompt: m\n",
	} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(home, name), []byte(text), 0o644))
	}
	r := &waitRig{pt: &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}, prefix: "moortw-" + randHex(t, 4)}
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
	r.machine = domain.RunnerID(mid)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + r.pt.addr + "/runner/link", "-id", mid, "-key", keyFile, "-prefix", r.prefix, "-slots", "1"}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, r.pt, mid) == "linked" })
	db, err := store.Open(context.Background(), r.pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	r.db, r.svc = db, task.New(db, clock{}, standinTasks)
	return r
}

// run starts the saved task check on the repository and waits for it to run.
func (r *waitRig) run(t *testing.T) domain.TaskID {
	t.Helper()
	var got struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	r.pt.call(t, "POST", "/api/task-specs/check/run", map[string]string{"input": "example-org/shop-web"}, &got)
	id := domain.TaskID(got.Task.ID)
	eventually(t, 3*time.Minute, "the starter running", taskIs(t, r.db, id, domain.Running))
	return id
}

// A task that started another and waits for it holds no slot and no Box: the one slot of its machine runs the started
// task, its Box stops, its page says which task it waits for, and once that task ends its machine types the line of
// how it ended into its terminal and it runs again in the same run, ahead of a task queued meanwhile. Its Box was asleep
// all along and is awake before that line, so the agent's first command after the line, with no box_start, finds the
// file and the server it left and no row says the Box started again.
func TestATaskWaitsForTheTaskItStartedWithoutHoldingItsSlot(t *testing.T) {
	r := newWaitRig(t)
	parent := r.run(t)
	var third domain.TaskID
	t.Cleanup(func() { r.cancelLeft(t, parent, third) })
	desk := r.prefix + "-" + string(parent) + "-desk"
	run := func(cmd string) string { return call("box_exec", map[string]any{"name": "main", "command": cmd}) }
	got := playTools(t, desk, call("box_start", map[string]any{"name": "main"})+run("echo kept-over-the-wait > ~/note")+run(counterServe)+
		call("task_start", map[string]any{"name": "map"})+call("task_wait", nil)+
		"wait "+domain.StartsEndedPrefix+"\n"+run("cat ~/note; "+counterAsk)+held, 5)
	pid, count := counterReply(t, got[2])
	wantText(t, "task_start", got[3], `^started task \d+ on example-org/shop-web`)
	child := domain.TaskID(regexp.MustCompile(`^started task (\d+)`).FindStringSubmatch(got[3].text)[1])
	wantText(t, "task_wait", got[4], `^Waiting for map #`+string(child)+` http\S+/tasks/`+string(child)+`\. End your turn now\.`)
	t.Logf("task_start answered %q\ntask_wait answered %q", got[3].text, got[4].text)
	r.waitingHoldsNoSlot(t, parent, child)
	var err error
	third, err = r.db.NextTaskID(context.Background())
	must(t, err)
	_, err = r.svc.StartByPerson(context.Background(), task.StartInput{ID: third, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Third", By: "Mia"})
	must(t, err)
	_, err = r.svc.Cancel(context.Background(), child)
	must(t, err)
	standinWait(t, desk, 2*time.Minute, "the starter heard how its started task ended", func() bool {
		return strings.Contains(playOut(t, desk), "heard "+domain.StartsEndedPrefix)
	})
	eventually(t, time.Minute, "the starter running again", taskIs(t, r.db, parent, domain.Running))
	line := "standin heard: " + domain.StartsEndedPrefix + " map #" + string(child) + " cancelled"
	if s := screen(t, r.pt, parent); !strings.Contains(s, line) {
		t.Errorf("the starter's terminal shows:\n%s\nwant %q", s, line)
	}
	var woke []answer
	standinWait(t, desk, 3*time.Minute, "the woken starter's command", func() bool {
		woke = answers(playOut(t, desk))
		return len(woke) >= 6
	})
	wantText(t, "box_exec after the wake", woke[5], "kept-over-the-wait")
	if pid2, count2 := counterReply(t, woke[5]); pid2 != pid || count2 != count+1 {
		t.Errorf("the server answered pid %s count %d before the wait and pid %s count %d after the line, want the same pid and the count one up", pid, count, pid2, count2)
	}
	t.Logf("before the wait: %q; after the line: %q", got[2].text, woke[5].text)
	r.wantAwakeBeforeTheLine(t, parent)
	if st, err := r.db.Load(context.Background(), third); err != nil || st.State != domain.Queued {
		t.Errorf("the third task is %s, %v; want queued while the starter holds the one slot", st.State, err)
	}
	t.Logf("the starter's screen:\n%s", screen(t, r.pt, parent))
	for _, id := range []domain.TaskID{parent, third} {
		_, err := r.svc.Cancel(context.Background(), id)
		must(t, err)
	}
	eventually(t, 2*time.Minute, "the tasks' containers, networks and volumes removed", func() bool { return len(remaining(t, r.prefix)) == 0 })
}

// wantAwakeBeforeTheLine checks the starter's main Box rows go from asleep to ready with no start between, and that the
// ready row came before the note that its line went in.
func (r *waitRig) wantAwakeBeforeTheLine(t *testing.T, id domain.TaskID) {
	t.Helper()
	states := boxRows(t, r.db, id)
	if i := slices.Index(states, domain.BoxAsleep); i < 0 || !slices.Equal(states[i+1:], []domain.BoxState{domain.BoxReady}) {
		t.Errorf("Box rows %v, want it asleep, then ready with no start between", states)
	}
	rows, err := r.db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	ready, line := readyAfterAsleep(rows), lineOutRow(rows)
	if ready == 0 || line == 0 || ready > line {
		t.Errorf("the Box was ready again at row %d and the line went in at row %d, want the Box awake before the line", ready, line)
	}
	t.Logf("Box rows %v; ready again at row %d, the line in at row %d", states, ready, line)
}

// readyAfterAsleep is the seq of the first main Box row of ready that follows an asleep one, or 0.
func readyAfterAsleep(rows []domain.EventRow) int64 {
	asleep := false
	for _, row := range rows {
		var b domain.BoxData
		if row.Kind != domain.KindBox || json.Unmarshal(row.Data, &b) != nil || (b.Name != "" && b.Name != string(domain.MainBox)) {
			continue
		}
		if asleep && b.State == domain.BoxReady {
			return row.Seq
		}
		asleep = asleep || b.State == domain.BoxAsleep
	}
	return 0
}

// lineOutRow is the seq of the first note that a line went into the terminal, or 0.
func lineOutRow(rows []domain.EventRow) int64 {
	for _, row := range rows {
		var n domain.NoteData
		if row.Kind != domain.KindNote || json.Unmarshal(row.Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseLineOut {
			return row.Seq
		}
	}
	return 0
}

// cancelLeft cancels the tasks a test that stopped early left running, the starter's started tasks with them, so their
// containers go before the runner stops.
func (r *waitRig) cancelLeft(t *testing.T, parent, third domain.TaskID) {
	t.Helper()
	started, _ := r.db.StartedBy(context.Background(), parent)
	ids := []domain.TaskID{parent, third}
	for _, s := range started {
		ids = append(ids, s.ID)
	}
	for _, id := range ids {
		if id != "" {
			_, _ = r.svc.Cancel(context.Background(), id)
		}
	}
	waitFor(2*time.Minute, func() bool { return len(remaining(t, r.prefix)) == 0 })
}

// waitingHoldsNoSlot checks the starter waits for child with its Box asleep, while child runs on the one slot, and that
// its page names child.
func (r *waitRig) waitingHoldsNoSlot(t *testing.T, parent, child domain.TaskID) {
	t.Helper()
	eventually(t, time.Minute, "the starter waiting for its started task", func() bool {
		st, err := r.db.Load(context.Background(), parent)
		must(t, err)
		return st.WaitsForStarted()
	})
	eventually(t, 3*time.Minute, "the started task placed on the one slot", taskIs(t, r.db, child, domain.Running))
	m, err := r.db.Machine(context.Background(), r.machine)
	if must(t, err); m.Running != 1 {
		t.Errorf("the machine holds %d slots, want 1: the started task's alone", m.Running)
	}
	eventually(t, time.Minute, "the starter's Box asleep", func() bool { return slices.Contains(notePhases(t, r.db, parent), domain.PhaseBoxAsleep) })
	var snap struct {
		Task struct {
			WaitingFor struct {
				Reason, Text string
				Tasks        []string
			} `json:"waiting_for"`
		} `json:"task"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(parent), nil, &snap)
	if w := snap.Task.WaitingFor; w.Reason != string(domain.WaitStartedTasks) || !strings.HasPrefix(w.Text, "Waiting for map #"+string(child)+" to end.") {
		t.Errorf("waiting_for = %+v", w)
	}
	t.Logf("the page's waiting_for: %+v", snap.Task.WaitingFor)
}

// notePhases are the phases of the task's notes, in order.
func notePhases(t *testing.T, db *store.Store, id domain.TaskID) []string {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			phase, _ := domain.NotePhase(n.Text)
			out = append(out, phase)
		}
	}
	return out
}
