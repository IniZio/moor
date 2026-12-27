package task_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// works is the runner telling that the agent of task id works, after n ended turns.
func (h *harness) works(id domain.TaskID, n int64) task.Outcome {
	h.t.Helper()
	return h.ok(h.report(id, task.Report{Kind: task.Working, Turn: n}))
}

// hears is a person's line to task id, which the runner types into the agent once it is stored.
func (h *harness) hears(id domain.TaskID, text string) {
	h.t.Helper()
	h.ok(h.svc.Hear(h.ctx(), id, line("mei", text)))
}

// idleHolding says what is wrong with task id unless it is idle, holds its slot and has a park time.
func (h *harness) idleHolding(id domain.TaskID) string {
	got := h.get(id)
	if !got.Idle() || got.HoldsNoSlot() || got.IdleUntil.IsZero() {
		return fmt.Sprintf("%s awaits %q, holds no slot %v, park at %v; want idle with its slot and a park time", got.State, got.Awaits, got.HoldsNoSlot(), got.IdleUntil)
	}
	return ""
}

// Lines a person writes while the agent of a thread's task works go into that turn. The turn's end idles the task with
// its park time, and ten idle minutes later it gives up its slot.
func TestLinesTheAgentTakesInsideItsTurnLeaveTheThreadIdleAfterIt(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 3} {
		if why := linesInsideTurn(newHarness(t), n); why != "" {
			t.Errorf("%d lines: %s", n, why)
		}
	}
}

// linesInsideTurn has n lines go into a running thread's turn, then the turn end and ten minutes, and says what went wrong.
func linesInsideTurn(h *harness, n int) string {
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	for i := range n {
		h.hears(id, fmt.Sprintf("also the footer %d", i))
		if got := h.get(id).State; got != domain.Running {
			return fmt.Sprintf("task is %s after line %d, want running", got, i+1)
		}
	}
	h.turn(id, 1)
	if why := h.idleHolding(id); why != "" {
		return "after the turn's end " + why
	}
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.Awaits != domain.AwaitsIdleParked || !got.HoldsNoSlot() {
		return fmt.Sprintf("ten minutes on the task awaits %q, holds no slot %v; want it parked", got.Awaits, got.HoldsNoSlot())
	}
	return ""
}

// heardFirst tells whether the task stored the line before the end of turn 1: the runner then typed it while the agent
// worked, so the agent may have taken it inside that turn.
func heardFirst(h *harness, id domain.TaskID) bool {
	rows := h.mem.Events(id)
	turn := domain.NoteText(domain.PhaseTurn, "1")
	msg := slices.IndexFunc(rows, func(r domain.EventRow) bool { return r.Kind == domain.KindMessage })
	end := slices.IndexFunc(rows, func(r domain.EventRow) bool {
		var d domain.NoteData
		return r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && d.Text == turn
	})
	return msg >= 0 && end >= 0 && msg < end
}

// A line and the end of a turn reach two replicas in the same instant. Whatever order they are stored in, the task ends
// where the runner's last report says. A line stored first may go into the ending turn, after which the task idles; a
// line typed after the end begins a turn, which the runner reports as working and then ended.
func TestALineAndATurnEndAtOnceEndWhereTheRunnersLastReportSays(t *testing.T) {
	t.Parallel()
	for run := range 50 {
		for _, inside := range []bool{true, false} {
			if why := lineAtTheEnd(newHarness(t), inside); why != "" {
				t.Fatalf("run %d, line inside the turn %v: %s", run, inside, why)
			}
		}
	}
}

// lineAtTheEnd has two replicas take a line and the end of turn 1 at once, then the runner's reports that follow, and
// says what went wrong. A line stored before the end went into the turn when inside says so, and no report follows.
func lineAtTheEnd(h *harness, inside bool) string {
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	r := h.get(id).Run
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = task.New(h.mem, h.clock, cfg).Hear(h.ctx(), id, line("mei", "also the footer")) })
	wg.Go(func() {
		_, _ = task.New(h.mem, h.clock, cfg).Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: r, Runner: "r1", Turn: 1})
	})
	wg.Wait()
	if inside && heardFirst(h, id) {
		return h.idleHolding(id)
	}
	h.works(id, 1)
	if got := h.get(id).State; got != domain.Running {
		return fmt.Sprintf("the agent works on the line, but the task is %s", got)
	}
	h.turn(id, 2)
	return h.idleHolding(id)
}

// A line to an idle thread's task begins a turn, so the task runs at once, takes a publish, and idles at that turn's end.
// The working line of that turn changes nothing more.
func TestALineAfterTheTurnsEndRunsTheThreadTakesAPublishAndIdlesAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	h.turn(id, 1)
	h.hears(id, "also the footer")
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s after a line to it idle, want running", got)
	}
	h.publish(id, "d2")
	if out := h.works(id, 1); len(out.Events) != 0 {
		t.Errorf("the working line after the wake wrote %d rows, want none", len(out.Events))
	}
	h.turn(id, 2)
	if why := h.idleHolding(id); why != "" {
		t.Fatal(why)
	}
}

// Reports that arrive late or twice change nothing: the end of turn 1 after the agent works on turn 2, a working line
// from before an end, and a working line heard twice.
func TestALateOrRepeatedSessionReportChangesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	h.turn(id, 1)
	h.works(id, 0)
	if why := h.idleHolding(id); why != "" {
		t.Fatalf("a working line from before the end of turn 1: %s", why)
	}
	h.works(id, 1)
	version := h.get(id).Version
	if out := h.works(id, 1); len(out.Events) != 0 || h.get(id).Version != version {
		t.Errorf("a working line heard twice wrote %d rows, version %d to %d; want nothing", len(out.Events), version, h.get(id).Version)
	}
	h.turn(id, 1)
	if got := h.get(id).State; got != domain.Running {
		t.Errorf("the end of turn 1 heard after the agent works on turn 2 left the task %s, want running", got)
	}
}

// A working line on an idle thread's task, as on a turn no person started, runs the task; its end idles it again.
func TestTheAgentWorkingRunsAnIdleThreadsTask(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.turn(id, 1)
	h.works(id, 1)
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s while its agent works, want running", got)
	}
	h.turn(id, 2)
	if why := h.idleHolding(id); why != "" {
		t.Fatal(why)
	}
}

// A publish from an idle thread's task, as from a turn too short to be heard working, is taken and runs the task.
func TestAPublishFromAnIdleThreadsTaskRunsIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.turn(id, 1)
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"}); err != nil {
		t.Fatalf("publish from the idle task: %v", err)
	}
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s after its publish, want running", got)
	}
	h.turn(id, 2)
	if why := h.idleHolding(id); why != "" {
		t.Fatal(why)
	}
}
