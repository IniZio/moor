package e2e

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A task that waits long for a person gives its one slot to another task's Box: its own sleeps with everything in it kept. A
// person answers while the other Box holds the slot, so the answer is typed only once that task ends, ahead of the Box of a
// third task that waited before the answer. The Box was paused all along: the agent's first command after the answer, with no box_start,
// finds its files and the server it started before the ask, the same process with its counter carried on.
func TestATaskThatWaitsLongForAPersonFreesItsSlotAndGetsTheAnswerWithItBack(t *testing.T) {
	r := newWaitRig(t)
	ctx := context.Background()
	asker := r.run(t)
	var second, third domain.TaskID
	t.Cleanup(func() { r.cancelLeft(t, asker, second); r.cancelLeft(t, asker, third) })
	desk := r.prefix + "-" + string(asker) + "-desk"
	box := r.prefix + "-" + string(asker) + "-box"
	run := func(cmd string) string { return call("box_exec", map[string]any{"name": "main", "command": cmd}) }
	got := playTools(t, desk, call("box_start", map[string]any{"name": "main"})+run("echo kept-over-the-wait > ~/note")+run(counterServe)+
		call("ask", map[string]any{"question": "Which greeting?"})+"wait moor answer to ask\n"+run("cat ~/note; "+counterAsk)+held, 4)
	pid, count := counterReply(t, got[2])
	eventually(t, time.Minute, "the task waiting for a person", taskIs(t, r.db, asker, domain.Waiting))
	r.passParkTime(t, asker)
	eventually(t, time.Minute, "the slot given up", func() bool { return r.load(t, asker).GaveUpSlot() })
	eventually(t, time.Minute, "its Box asleep", func() bool { return slices.Contains(notePhases(t, r.db, asker), domain.PhaseBoxAsleep) })
	r.wantPaused(t, asker, box)
	second = r.queue(t, "Second")
	r.startsMain(t, second, domain.BoxReady)
	third = r.queue(t, "Third")
	r.startsMain(t, third, domain.BoxQueued)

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
	standinWait(t, desk, 4*time.Minute, "the answered agent's command", func() bool {
		got = answers(playOut(t, desk))
		return len(got) >= 5
	})
	wantText(t, "box_exec after the answer", got[4], "kept-over-the-wait")
	s := r.wantWokenAsItWas(t, asker, got[2], got[4], pid, count)
	if n := strings.Count(playOut(t, desk), "heard moor answer to ask"); n != 1 {
		t.Errorf("the agent heard the answer %d times, want once", n)
	}
	if a, rows := r.load(t, asker), boxRows(t, r.db, third); a.State != domain.Running || rows[len(rows)-1] != domain.BoxQueued {
		t.Errorf("the answered task is %s and the third's Box rows %v, want running and its Box waiting", a.State, rows)
	}
	t.Logf("waiting_for: %+v\nthe agent's screen:\n%s", snap.Task.WaitingFor, s)
}

// startsMain has the agent of id ask for its Box and waits until that Box is in state.
func (r *waitRig) startsMain(t *testing.T, id domain.TaskID, state domain.BoxState) {
	t.Helper()
	eventually(t, 3*time.Minute, "task "+string(id)+" running", taskIs(t, r.db, id, domain.Running))
	desk := r.prefix + "-" + string(id) + "-desk"
	deskWrite(t, desk, "/desk/script", call("box_start", map[string]any{"name": "main"})+held)
	deskWrite(t, desk, "/desk/go", "")
	eventually(t, 3*time.Minute, "its Box "+string(state), func() bool {
		rows := boxRows(t, r.db, id)
		return len(rows) > 0 && rows[len(rows)-1] == state
	})
}

// counterServe starts a server in the Box that answers each request with its pid and a count it keeps in memory alone,
// and asks it once; counterAsk asks it again.
const (
	counterAsk   = `for i in $(seq 50); do curl -fs 127.0.0.1:4242/ && break; sleep 0.2; done`
	counterServe = `cat > /tmp/count.py <<'EOF'
import http.server, os
n = 0
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        global n
        n += 1
        self.send_response(200)
        self.end_headers()
        self.wfile.write(f"counter {os.getpid()} {n}\n".encode())
    def log_message(self, *args):
        pass
http.server.HTTPServer(("127.0.0.1", 4242), H).serve_forever()
EOF
setsid -f python3 /tmp/count.py >/dev/null 2>&1; ` + counterAsk
)

var counterLine = regexp.MustCompile(`counter (\d+) (\d+)`)

func counterReply(t *testing.T, a answer) (string, int) {
	t.Helper()
	m := counterLine.FindStringSubmatch(a.text)
	if a.error || m == nil {
		t.Fatalf("box_exec answered %q (error %v), want the server's pid and count", a.text, a.error)
	}
	n, err := strconv.Atoi(m[2])
	must(t, err)
	return m[1], n
}

// wantPaused checks the Box's container is paused on the host and its rows end asleep.
func (r *waitRig) wantPaused(t *testing.T, id domain.TaskID, box string) {
	t.Helper()
	paused, rows := strings.TrimSpace(mustRun(t, "docker", "inspect", "-f", "{{.State.Status}}", box)), boxRows(t, r.db, id)
	if paused != "paused" || len(rows) == 0 || rows[len(rows)-1] != domain.BoxAsleep {
		t.Errorf("after the park the Box container is %s and its rows %v, want paused and asleep", paused, rows)
	}
	t.Logf("after the park: container %s, Box rows %v", paused, rows)
}

// wantWokenAsItWas checks the server answered after the wake from the same process with its count one up, the agent was
// typed its answer and no line that its Boxes are stopped, and the Box went from asleep to ready with no start between.
// It gives the agent's screen.
func (r *waitRig) wantWokenAsItWas(t *testing.T, id domain.TaskID, before, after answer, pid string, count int) string {
	t.Helper()
	if pid2, count2 := counterReply(t, after); pid2 != pid || count2 != count+1 {
		t.Errorf("the server answered pid %s count %d before the ask and pid %s count %d after the answer, want the same pid and the count one up", pid, count, pid2, count2)
	}
	s := screen(t, r.pt, id)
	if !strings.Contains(s, "standin heard: moor answer to ask 1: Hello") || strings.Contains(s, "Boxes are stopped") {
		t.Errorf("the agent's screen:\n%s\nwant the answer typed and no line that its Boxes are stopped", s)
	}
	rows := boxRows(t, r.db, id)
	if i := slices.Index(rows, domain.BoxAsleep); i < 0 || !slices.Equal(rows[i+1:], []domain.BoxState{domain.BoxReady}) {
		t.Errorf("Box rows %v, want it asleep, then ready with no start between", rows)
	}
	t.Logf("before the ask: %q; after the answer: %q; Box rows %v", before.text, after.text, rows)
	return s
}

// boxRows are the states the rows of the task's main Box went through, in order.
func boxRows(t *testing.T, db *store.Store, id domain.TaskID) []domain.BoxState {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	var out []domain.BoxState
	for _, r := range rows {
		var b domain.BoxData
		if r.Kind == domain.KindBox && json.Unmarshal(r.Data, &b) == nil && (b.Name == "" || b.Name == string(domain.MainBox)) {
			out = append(out, b.State)
		}
	}
	return out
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
