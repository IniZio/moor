package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// polled tells each read of a task, so a test learns that a wait has looked at it again.
type polled struct {
	fakeTasks
	reads  chan struct{}
	awaits domain.Awaits
}

func (p polled) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	select {
	case p.reads <- struct{}{}:
	default:
	}
	t, err := p.fakeTasks.Load(ctx, id)
	t.Awaits = p.awaits
	return t, err
}

// waitRig is task 11 running, and a portal whose waits tell each read of it.
func waitRig(t *testing.T, awaits domain.Awaits, tune func(*Config, *Deps)) (*personRig, *httptest.Server, chan struct{}) {
	t.Helper()
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.setState("11", domain.Running)
	reads := make(chan struct{}, 1000)
	srv := g.toolPortal(t, func(c *Config, d *Deps) {
		d.Tasks = polled{fakeTasks{g: g}, reads, awaits}
		if tune != nil {
			tune(c, d)
		}
	})
	return g, srv, reads
}

// startWait calls task_wait as mia and gives its answer once it comes.
func startWait(t *testing.T, srv *httptest.Server, args map[string]any) <-chan string {
	t.Helper()
	answer := make(chan string, 1)
	go func() {
		text, _ := asPerson(t, srv, "mia.session", "task_wait", args)
		answer <- text
	}()
	return answer
}

// stillWaiting reads the task n more times, which a wait only does while it waits, and checks it has not answered.
func stillWaiting(t *testing.T, reads chan struct{}, answer <-chan string, n int) {
	t.Helper()
	for range n {
		select {
		case <-reads:
		case text := <-answer:
			t.Fatalf("the wait answered while the task still ran: %q", text)
		case <-time.After(10 * time.Second):
			t.Fatal("the wait never read the task")
		}
	}
}

func waitAnswer(t *testing.T, answer <-chan string) string {
	t.Helper()
	select {
	case text := <-answer:
		return text
	case <-time.After(10 * time.Second):
		t.Fatal("the wait never answered")
		return ""
	}
}

func TestTaskWaitWakesWhenTheTaskEndsAndAnswersAsTaskReadDoes(t *testing.T) {
	g, srv, reads := waitRig(t, "", nil)
	answer := startWait(t, srv, map[string]any{"task": "11"})
	stillWaiting(t, reads, answer, 5)
	g.setState("11", domain.Failed)
	text := waitAnswer(t, answer)
	read, _ := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11"})
	if !strings.HasPrefix(text, "task 11 failed\n") || text != read || strings.Contains(text, "still working") {
		t.Errorf("wait %q, read %q", text, read)
	}
}

func TestTaskWaitWakesWhenTheAgentsTurnEndsOrTheTaskWaitsForAPerson(t *testing.T) {
	for state, head := range map[domain.State]string{domain.Done: "task 11 done\n", domain.Waiting: "task 11 waiting\n"} {
		g, srv, reads := waitRig(t, "", nil)
		answer := startWait(t, srv, map[string]any{"task": "11"})
		stillWaiting(t, reads, answer, 5)
		g.setState("11", state)
		if text := waitAnswer(t, answer); !strings.HasPrefix(text, head) {
			t.Errorf("%s: %q, want it to start %q", state, text, head)
		}
	}
}

// restingTasks gives task 11 running with its agent's turn ended once rested is set, as a free prompt stands until its idle time is up.
type restingTasks struct {
	TaskReader
	rested *atomic.Bool
}

func (r restingTasks) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := r.TaskReader.Load(ctx, id)
	if r.rested.Load() {
		t.IdleUntil = time.Now().Add(domain.IdleDone)
	}
	return t, err //nolint:wrapcheck // the rig's own error
}

func TestTaskWaitWakesWhenAFreePromptsTurnEndsThoughTheTaskStillRuns(t *testing.T) {
	var rested atomic.Bool
	_, srv, reads := waitRig(t, "", func(_ *Config, d *Deps) { d.Tasks = restingTasks{d.Tasks, &rested} })
	answer := startWait(t, srv, map[string]any{"task": "11"})
	stillWaiting(t, reads, answer, 5)
	rested.Store(true)
	if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 running\n") {
		t.Errorf("%q, want the task read at once", text)
	}
}

func TestTaskWaitKeepsWaitingOnATaskThatHoldsNoSlotForItsStartedTasks(t *testing.T) {
	g, srv, reads := waitRig(t, domain.AwaitsStarted, func(c *Config, _ *Deps) { c.BoxWait = 200 * time.Millisecond })
	g.setState("11", domain.Waiting)
	answer := startWait(t, srv, map[string]any{"task": "11"})
	stillWaiting(t, reads, answer, 3)
	if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 is still working: call task_wait again with after=") {
		t.Errorf("answered %q", text)
	}
}

func TestTaskWaitAnswersAtItsBoundThatTheTaskStillWorksAndWhereToGoOn(t *testing.T) {
	g, srv, reads := waitRig(t, "", func(c *Config, _ *Deps) { c.BoxWait = 50 * time.Millisecond })
	g.say(t, "11", domain.RoleAgent, "working")
	last := itoa(lastSeqOf(g, "11"))
	answer := startWait(t, srv, map[string]any{"task": "11"})
	stillWaiting(t, reads, answer, 3)
	text := waitAnswer(t, answer)
	if want := "task 11 is still working: call task_wait again with after=" + last + "\ntask 11 running\n"; !strings.HasPrefix(text, want) || !strings.HasSuffix(text, "last row: "+last+"\n") {
		t.Errorf("answered %q, want it to start %q and end with the last row", text, want)
	}
}

func TestTaskWaitAnswersWhenTheReplicaStops(t *testing.T) {
	stopping := make(chan struct{})
	_, srv, reads := waitRig(t, "", func(c *Config, _ *Deps) { c.Stopping = stopping })
	answer := startWait(t, srv, map[string]any{"task": "11"})
	stillWaiting(t, reads, answer, 3)
	close(stopping)
	if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 is still working: call task_wait again with after=") {
		t.Errorf("answered %q", text)
	}
}

func TestTaskWaitOnATaskAlreadyWhereItEndsAnswersAtOnceUnlessNothingCameSinceTheRowYouHave(t *testing.T) {
	g, srv, _ := waitRig(t, "", func(c *Config, _ *Deps) { c.BoxWait = 50 * time.Millisecond })
	g.say(t, "11", domain.RoleAgent, "finished")
	g.note(t, "11", domain.NoteText(domain.PhaseTurn, "1"))
	g.setState("11", domain.Done)
	last := lastSeqOf(g, "11")
	for _, after := range []int64{0, last - 1} {
		if text, _ := asPerson(t, srv, "mia.session", "task_wait", map[string]any{"task": "11", "after": after}); !strings.HasPrefix(text, "task 11 done\n") {
			t.Errorf("after %d: %q, want it at once", after, text)
		}
	}
	answer := startWait(t, srv, map[string]any{"task": "11", "after": last})
	if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 is still working: call task_wait again with after="+itoa(last)+"\n") {
		t.Errorf("after the last row: %q, want a wait that runs to its bound", text)
	}
	g.setState("11", domain.Cancelled)
	if text, _ := asPerson(t, srv, "mia.session", "task_wait", map[string]any{"task": "11", "after": last}); !strings.HasPrefix(text, "task 11 cancelled\n") {
		t.Errorf("a task that ended for good: %q", text)
	}
}

func (g *personRig) note(t *testing.T, id domain.TaskID, text string) {
	t.Helper()
	if _, err := g.svc.Report(context.Background(), id, task.Report{Kind: task.Noted, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskWaitOnATaskAtRestSleepsThroughHousekeepingAndWakesOnTheNextTurnEnd(t *testing.T) {
	g, srv, reads := waitRig(t, domain.AwaitsIdle, nil)
	g.setState("11", domain.Waiting)
	answer := startWait(t, srv, map[string]any{"task": "11", "after": lastSeqOf(g, "11")})
	stillWaiting(t, reads, answer, 3)
	g.note(t, "11", domain.NoteText(domain.PhaseParked, "2026-12-05T09:10:00Z"))
	stillWaiting(t, reads, answer, 5)
	g.note(t, "11", domain.NoteText(domain.PhaseTurn, "2"))
	if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 waiting\n") || !strings.Contains(text, domain.PhaseParked) {
		t.Errorf("answered %q, want the task as it stands with every row since", text)
	}
}
