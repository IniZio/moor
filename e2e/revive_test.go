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

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// reviveBound is how long a stopped task may take to run again: a tick every 2 s, then docker start and the session.
const reviveBound = 2 * time.Minute

type part struct{ id, name, state string }

func (l *lazyTask) parts(t *testing.T) []part {
	t.Helper()
	out := mustRun(t, "docker", "ps", "-a", "--filter", "label=moor.product="+l.prefix, "--filter", "label=moor.task="+string(l.id),
		"--format", `{{.ID}} {{.Label "moor.part"}} {{.State}}`)
	var got []part
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) == 3 {
			got = append(got, part{f[0], f[1], f[2]})
		}
	}
	slices.SortFunc(got, func(a, b part) int { return strings.Compare(a.name, b.name) })
	return got
}

// stopAsAReboot stops the runner and the task's running containers but its Boxes, as a host restart does, then starts
// the runner again: a runner left up revives the first part to stop before the rest have.
func (l *lazyTask) stopAsAReboot(t *testing.T) ([]part, time.Time) {
	t.Helper()
	var stopped []part
	ids := []string{"stop"}
	for _, p := range l.parts(t) {
		if _, box := domain.BoxOfPart(p.name); !box && p.state == "running" {
			stopped, ids = append(stopped, p), append(ids, p.id)
		}
	}
	if len(stopped) == 0 {
		t.Fatal("the task has no running container but its Box")
	}
	l.runner.p.stop(t)
	mustRun(t, "docker", ids...)
	l.runner.restart()
	return stopped, time.Now()
}

// stopOneByOne docker stops each running container but the Boxes in turn, first first, the runner left up.
func (l *lazyTask) stopOneByOne(t *testing.T, first string) []part {
	t.Helper()
	var stopped []part
	for _, p := range l.parts(t) {
		if _, box := domain.BoxOfPart(p.name); !box && p.state == "running" {
			stopped = append(stopped, p)
		}
	}
	i := slices.IndexFunc(stopped, func(p part) bool { return p.name == first })
	if i < 0 || len(stopped) < 2 {
		t.Fatalf("the task runs %v, want %s and more but its Box", stopped, first)
	}
	stopped = append([]part{stopped[i]}, slices.Delete(slices.Clone(stopped), i, i+1)...)
	for _, p := range stopped {
		mustRun(t, "docker", "stop", p.id)
	}
	return stopped
}

func (l *lazyTask) revivedNotes(t *testing.T) []domain.EventRow {
	t.Helper()
	return slices.DeleteFunc(l.rows(t, domain.KindNote), func(r domain.EventRow) bool {
		var n domain.NoteData
		phase := ""
		if json.Unmarshal(r.Data, &n) == nil {
			phase, _ = domain.NotePhase(n.Text)
		}
		return phase != domain.PhaseRevived
	})
}

func (l *lazyTask) revivedAfter(t *testing.T, stopped time.Time) domain.EventRow {
	t.Helper()
	eventually(t, reviveBound, "the revived note", func() bool {
		if got := l.load(t); got.State == domain.Failed {
			t.Fatalf("the stopped task failed: %s", got.Failure)
		}
		return len(l.revivedNotes(t)) > 0
	})
	note := l.revivedNotes(t)[0]
	t.Logf("revived %s after the runner started again", note.At.Sub(stopped).Round(100*time.Millisecond))
	return note
}

func (l *lazyTask) load(t *testing.T) domain.Task {
	t.Helper()
	got, err := l.db.Load(context.Background(), l.id)
	must(t, err)
	return got
}

func (l *lazyTask) failed(t *testing.T) domain.Task {
	t.Helper()
	eventually(t, reviveBound, "the task failed", func() bool { return l.load(t).State == domain.Failed })
	return l.load(t)
}

func runningAgain(t *testing.T, l *lazyTask, stopped []part) {
	t.Helper()
	eventually(t, reviveBound, "the stopped containers running again", func() bool {
		now := l.parts(t)
		return !slices.ContainsFunc(stopped, func(s part) bool {
			return !slices.Contains(now, part{s.id, s.name, "running"})
		})
	})
}

// startDone waits for the checkout and the prompt, which a revive does not do again.
func startDone(t *testing.T, l *lazyTask) {
	t.Helper()
	eventually(t, 3*time.Minute, "the checkout and the prompt", func() bool {
		phases := notePhases(t, l.db, l.id)
		return slices.Contains(phases, domain.PhaseCheckout) && slices.Contains(phases, domain.PhasePrompt)
	})
}

func revivedLinesHeard(screen string) int {
	return strings.Count(screen, "standin heard: "+domain.RevivedOpening)
}

var againWords = regexp.MustCompile(`^the desk container exited with code \d+ again(, the \S+ container exited with code \d+ again)*, (under a minute|\d+ minutes?) after moor started (it|them) again$`)

// A host restart in the middle of an agent's turn leaves its task running: the same containers run again, one note
// says so, the agent is told once its turn was cut, and the next line reaches it. A second exit at once fails it.
func TestAMachineRestartMidTurnRevivesTheTaskAndTellsItsAgentOnce(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	startDone(t, l)
	box := wakeBox(t, desk)
	boxBefore := l.parts(t)
	stopped, at := l.stopAsAReboot(t)
	l.revivedAfter(t, at)
	runningAgain(t, l, stopped)
	if got := l.load(t); got.State != domain.Running {
		t.Fatalf("the revived task is %s: %s, want running", got.State, got.Failure)
	}
	eventually(t, time.Minute, "the agent told of the restart", func() bool { return revivedLinesHeard(screen(t, l.pt, l.id)) > 0 })
	b, _ := json.Marshal(map[string]string{"text": "after-the-restart"})
	post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	eventually(t, time.Minute, "the next line heard", func() bool {
		return strings.Contains(screen(t, l.pt, l.id), "standin heard: after-the-restart")
	})
	s := screen(t, l.pt, l.id)
	if n := revivedLinesHeard(s); n != 1 {
		t.Errorf("the agent heard the restart line %d times, want once:\n%s", n, s)
	}
	if n := len(l.revivedNotes(t)); n != 1 {
		t.Errorf("%d revived notes, want one", n)
	}
	if i := slices.IndexFunc(boxBefore, func(p part) bool { return p.name == "box" }); i < 0 || !slices.Contains(l.parts(t), boxBefore[i]) {
		t.Errorf("the Box %s was not left as found: before %v, now %v", box, boxBefore, l.parts(t))
	}

	t.Run("a second exit at once fails the task", func(t *testing.T) {
		mustRun(t, "docker", "stop", desk)
		got := l.failed(t)
		if !againWords.MatchString(got.Failure) {
			t.Errorf("the task failed with %q, want the desk's exit again", got.Failure)
		}
		endKeepWindow(t, l.svc, l.id)
		eventually(t, time.Minute, "the failed task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
	})
}

// docker stop on each container in turn, the runner up, revives the task once told; its desk stopped again fails it.
func TestContainersStoppedOneAfterAnotherWithTheRunnerUpReviveTheTask(t *testing.T) {
	for _, first := range []string{"desk", "deskproxy"} {
		t.Run(first+" first", func(t *testing.T) { revivedOneByOne(t, first) })
	}
}

func revivedOneByOne(t *testing.T, first string) {
	t.Helper()
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	startDone(t, l)
	at := time.Now()
	stopped := l.stopOneByOne(t, first)
	l.revivedAfter(t, at)
	eventually(t, reviveBound, "every stopped container running again", func() bool {
		if got := l.load(t); got.State == domain.Failed {
			t.Fatalf("the task failed: %s", got.Failure)
		}
		now := l.parts(t)
		return !slices.ContainsFunc(stopped, func(s part) bool { return !slices.Contains(now, part{s.id, s.name, "running"}) })
	})
	eventually(t, time.Minute, "the agent told of the restart", func() bool { return revivedLinesHeard(screen(t, l.pt, l.id)) > 0 })
	b, _ := json.Marshal(map[string]string{"text": "after-the-stops"})
	post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	eventually(t, time.Minute, "the next line heard", func() bool {
		return strings.Contains(screen(t, l.pt, l.id), "standin heard: after-the-stops")
	})
	if got := l.load(t); got.State != domain.Running {
		t.Fatalf("the revived task is %s: %s, want running", got.State, got.Failure)
	}
	if s := screen(t, l.pt, l.id); revivedLinesHeard(s) != 1 {
		t.Errorf("the agent heard the restart line %d times, want once:\n%s", revivedLinesHeard(s), s)
	}
	if n := len(l.revivedNotes(t)); n != 1 {
		t.Errorf("%d revived notes, want one", n)
	}
	mustRun(t, "docker", "stop", l.name("desk"))
	if got := l.failed(t); !againWords.MatchString(got.Failure) {
		t.Errorf("the task failed with %q, want the desk's exit again", got.Failure)
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, time.Minute, "the failed task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}

// A host restart while a task rests on its slot, its turn over and a person's answer owed, gives the slot up and
// types the agent nothing; the answer wakes it and reaches the agent.
func TestAMachineRestartWhileATaskRestsGivesUpItsSlotAndTheAnswerWakesIt(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	desk := l.name("desk")
	startDone(t, l)
	playTools(t, desk, call("ask", map[string]any{"question": "Which greeting?"})+"wait moor answer to ask\n"+held, 1)
	eventually(t, time.Minute, "the task waiting for a person", taskIs(t, l.db, l.id, domain.Waiting))
	_, err := l.svc.Report(context.Background(), l.id, task.Report{Kind: task.TurnEnded, Run: l.load(t).Run, Turn: 1})
	must(t, err)
	if got := l.load(t); !got.Awaits.HoldsSlot() {
		t.Fatalf("the resting task awaits %q, want it holding its slot", got.Awaits)
	}
	// The resumed agent does not play its script again.
	mustRun(t, "docker", "exec", desk, "rm", "-f", "/desk/go", "/desk/script")
	stopped, at := l.stopAsAReboot(t)
	l.revivedAfter(t, at)
	runningAgain(t, l, stopped)
	eventually(t, time.Minute, "the slot given up", func() bool { return l.load(t).GaveUpSlot() })
	time.Sleep(10 * time.Second)
	if s := screen(t, l.pt, l.id); strings.Contains(s, domain.RevivedOpening) {
		t.Errorf("the resting agent was typed the restart line:\n%s", s)
	}
	if got := l.load(t); got.State != domain.Waiting || !got.GaveUpSlot() {
		t.Errorf("the revived resting task is %s awaiting %q, want waiting without its slot", got.State, got.Awaits)
	}

	asks, err := l.db.Asks(context.Background(), l.id)
	if must(t, err); len(asks) != 1 {
		t.Fatalf("asks = %+v, want one", asks)
	}
	id := strconv.FormatInt(asks[0].ID, 10)
	l.pt.call(t, "POST", "/api/tasks/"+string(l.id)+"/asks/"+id+"/answer", map[string]string{"answer": "Hello"}, nil)
	standinWait(t, desk, 2*time.Minute, "the answer heard", func() bool {
		return strings.Contains(screen(t, l.pt, l.id), "standin heard: moor answer to ask "+id+": Hello")
	})
	eventually(t, time.Minute, "the task running again", taskIs(t, l.db, l.id, domain.Running))
	if n := len(l.revivedNotes(t)); n != 1 {
		t.Errorf("%d revived notes, want one", n)
	}
	l.cancel(t)
}

// A desk container removed from the host is no restart: its task fails naming it, and nothing starts it again.
func TestARemovedDeskFailsItsTaskAndIsNotRevived(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	mustRun(t, "docker", "rm", "-f", desk)
	got := l.failed(t)
	if !strings.Contains(got.Failure, "the desk container is gone") {
		t.Errorf("the task failed with %q, want the desk named as gone", got.Failure)
	}
	if n := len(l.revivedNotes(t)); n != 0 || exists(desk) {
		t.Errorf("%d revived notes and the desk there %v, want neither", n, exists(desk))
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, time.Minute, "the failed task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}
