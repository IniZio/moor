package e2e

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A task that waits long for a person gives its one slot to a queued task: its Box sleeps with everything in it kept. A person
// answers while the other task holds the slot, so the answer is typed only once that task ends, ahead of a third one
// queued before the answer, and the agent finds its files in the Box it starts again.
func TestATaskThatWaitsLongForAPersonFreesItsSlotAndGetsTheAnswerWithItBack(t *testing.T) {
	r := newWaitRig(t)
	ctx := context.Background()
	asker := r.run(t)
	var second, third domain.TaskID
	t.Cleanup(func() { r.cancelLeft(t, asker, second); r.cancelLeft(t, asker, third) })
	desk := r.prefix + "-" + string(asker) + "-desk"
	run := func(cmd string) string { return call("box_exec", map[string]any{"name": "main", "command": cmd}) }
	start := call("box_start", map[string]any{"name": "main"})
	playTools(t, desk, start+run("echo kept-over-the-wait > ~/note")+call("ask", map[string]any{"question": "Which greeting?"})+
		"wait moor answer to ask\n"+start+run("cat ~/note")+held, 3)
	eventually(t, time.Minute, "the task waiting for a person", taskIs(t, r.db, asker, domain.Waiting))
	r.passParkTime(t, asker)
	eventually(t, time.Minute, "the slot given up", func() bool { return r.load(t, asker).GaveUpSlot() })
	eventually(t, time.Minute, "its Box asleep", func() bool { return slices.Contains(notePhases(t, r.db, asker), domain.PhaseBoxAsleep) })
	second = r.queue(t, "Second")
	eventually(t, 3*time.Minute, "the second task on the one slot", taskIs(t, r.db, second, domain.Running))
	third = r.queue(t, "Third")

	asks, err := r.db.Asks(ctx, asker)
	if must(t, err); len(asks) != 1 {
		t.Fatalf("asks = %+v, want one", asks)
	}
	r.pt.call(t, "POST", "/api/tasks/"+string(asker)+"/asks/"+strconv.FormatInt(asks[0].ID, 10)+"/answer", map[string]string{"answer": "Hello"}, nil)
	var snap struct {
		Task struct {
			WaitingFor struct{ Reason, Text string } `json:"waiting_for"`
		} `json:"task"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(asker), nil, &snap)
	if snap.Task.WaitingFor.Reason != string(domain.WaitSlotBack) {
		t.Errorf("waiting_for = %+v, want a wait for a free slot", snap.Task.WaitingFor)
	}
	if got := r.load(t, asker); got.State != domain.Waiting || strings.Contains(playOut(t, desk), "heard ") {
		t.Errorf("the task is %s and its agent heard %q while the second task holds the slot", got.State, playOut(t, desk))
	}
	_, err = r.svc.Cancel(ctx, second)
	must(t, err)
	var got []answer
	standinWait(t, desk, 4*time.Minute, "the answered agent's Box start and command", func() bool {
		got = answers(playOut(t, desk))
		return len(got) >= 5
	})
	wantText(t, "box_start after the answer", got[3], "^main ready")
	wantText(t, "box_exec after the answer", got[4], "kept-over-the-wait")
	if n := strings.Count(playOut(t, desk), "heard moor answer to ask"); n != 1 {
		t.Errorf("the agent heard the answer %d times, want once", n)
	}
	if a, b := r.load(t, asker), r.load(t, third); a.State != domain.Running || b.State != domain.Queued {
		t.Errorf("the answered task is %s and the third %s, want running and queued", a.State, b.State)
	}
	t.Logf("waiting_for: %+v\nthe agent's screen:\n%s", snap.Task.WaitingFor, screen(t, r.pt, asker))
}

func (r *waitRig) load(t *testing.T, id domain.TaskID) domain.Task {
	t.Helper()
	got, err := r.db.Load(context.Background(), id)
	must(t, err)
	return got
}

func (r *waitRig) queue(t *testing.T, prompt string) domain.TaskID {
	t.Helper()
	id, err := r.db.NextTaskID(context.Background())
	must(t, err)
	_, err = r.svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: prompt, By: "Mia"})
	must(t, err)
	return id
}

// passParkTime ends the agent's turn, which a stand-in never does, and lets the time to answer pass in the store.
func (r *waitRig) passParkTime(t *testing.T, id domain.TaskID) {
	t.Helper()
	ctx := context.Background()
	_, err := r.svc.Report(ctx, id, task.Report{Kind: task.TurnEnded, Run: r.load(t, id).Run, Turn: 1})
	must(t, err)
	if r.load(t, id).IdleUntil.IsZero() {
		t.Fatal("the end of the turn did not start the time to answer")
	}
	conn, err := pgx.Connect(ctx, r.pt.dsn)
	must(t, err)
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "UPDATE tasks SET idle_until = now() - interval '1 second' WHERE id = $1", string(id))
	must(t, err)
}
