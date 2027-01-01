package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// cutNote is the note a task gets when the run deadline of cfg stops it with a command still running in its Box.
const cutNote = "Stopped at its time limit of 1 hour with a command still running in its Box."

// clearRunUntil saves id with no run deadline, as a task from before run deadlines, or one an older replica wrote, has.
func (h *harness) clearRunUntil(id domain.TaskID) {
	h.t.Helper()
	t := h.get(id)
	t.RunUntil = time.Time{}
	if _, err := h.mem.Save(h.ctx(), domain.TaskWrite{Task: t}); err != nil {
		h.t.Fatal(err)
	}
}

// A task with no run deadline holds nothing for a command that runs: it gives up its slot ParkAfter after its turn, as
// before commands held one, and not when it idled for IdleEnd.
func TestACommandOfATaskWithNoRunDeadlineHoldsNoSlot(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.clearRunUntil(id)
	h.command(id, 1, domain.CommandRunning, 0)
	h.turn(id, 1)
	h.advance(domain.ParkAfter)
	if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdleParked {
		t.Fatalf("task with no run deadline waits %q ParkAfter after its turn, want it parked", got.Awaits)
	}
}

// When moor stops the task's Boxes, the command that ran there runs no more: a person's message after the park runs the
// task on a new run deadline, and the dead command holds nothing past ParkAfter after the next turn.
func TestAParkLosesTheRunningCommand(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleWithCommand(1)
	h.advance(cfg.TimeLimit)
	if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdleParked || got.CommandRuns() {
		t.Fatalf("at its run deadline: waits %q, command runs %v; want parked with no command running", got.Awaits, got.CommandRuns())
	}
	h.command(id, 1, domain.CommandRunning, 0)
	h.ok(h.svc.Steer(h.ctx(), id))
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	h.ok(h.report(id, task.Report{Kind: task.Working, Turn: 1}))
	h.turn(id, 2)
	h.advance(domain.ParkAfter)
	if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdleParked {
		t.Fatalf("woken task waits %q ParkAfter after its next turn, want it parked: its command died with the park", got.Awaits)
	}
}

// A person's Stop, or End, stops the task's Boxes, so its command runs no more.
func TestAStopOrAnEndLosesTheRunningCommand(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(*harness, domain.TaskID){
		"stop": func(h *harness, id domain.TaskID) { h.ok(h.svc.Cancel(h.ctx(), id)) },
		"end":  func(h *harness, id domain.TaskID) { h.ok(h.svc.End(h.ctx(), id)) },
	} {
		h := newHarness(t)
		id := h.idleWithCommand(1)
		stop(h, id)
		if got := h.get(id); got.CommandRuns() {
			t.Errorf("%s: a %s task still has a running command", name, got.State)
		}
	}
}

// A free prompt whose turn ended with a command running is not done while it runs. Its end is typed to the agent, and
// the task is done IdleDone after the agent's next turn ends.
func TestAFreePromptWaitsForItsCommand(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	long := cfg
	long.TimeLimit = 4 * time.Hour
	h.svc = task.New(h.mem, h.clock, long)
	id := h.reach(domain.Plain, domain.Running)
	h.command(id, 1, domain.CommandRunning, 0)
	h.turn(id, 1)
	h.advance(domain.IdleDone)
	if got := h.parkSweep(id); got.State != domain.Running {
		t.Fatalf("free prompt with a running command is %s at IdleDone, want running", got.State)
	}
	h.advance(10 * time.Minute)
	h.command(id, 1, domain.CommandEnded, 0)
	want := "moor: exec 1 in Box main ended with exit code 0. box_exec's wait returns its output."
	if lines := owedLines(h.get(id)); len(lines) != 1 || lines[0] != want {
		t.Fatalf("owed %q at the command's end, want %q", lines, want)
	}
	h.ok(h.report(id, task.Report{Kind: task.CommandTold, Command: domain.Command{Box: domain.MainBox, N: 1}}))
	h.ok(h.report(id, task.Report{Kind: task.Working, Turn: 2}))
	h.advance(5 * time.Minute)
	h.turn(id, 2)
	h.advance(domain.IdleDone - time.Second)
	if got := h.parkSweep(id); got.State != domain.Running {
		t.Fatalf("free prompt is %s before IdleDone after its next turn, want running", got.State)
	}
	h.advance(time.Second)
	if got := h.parkSweep(id); got.State != domain.Done {
		t.Fatalf("free prompt is %s IdleDone after its next turn, want done", got.State)
	}
}

// A free prompt whose command never ends is stopped at its run deadline, with the note that says so, and owes its agent
// nothing.
func TestAFreePromptsCommandStopsAtTheDeadline(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.command(id, 1, domain.CommandRunning, 0)
	h.turn(id, 1)
	h.advance(cfg.TimeLimit - time.Second)
	if got := h.parkSweep(id); got.State != domain.Running {
		t.Fatalf("free prompt is %s before its deadline, want running", got.State)
	}
	h.advance(time.Second)
	got := h.parkSweep(id)
	if got.State != domain.Done || got.CommandRuns() || len(owedLines(got)) != 0 {
		t.Fatalf("at its deadline: %s, command runs %v, owed %q; want done with nothing running or owed", got.State, got.CommandRuns(), owedLines(got))
	}
	if n := h.notes(id, cutNote); n != 1 {
		t.Errorf("%d notes %q, want one", n, cutNote)
	}
}

// The run deadline that stops a thread's command says so once, in a note and on the thread's status line, and types
// nothing to the agent, whose Box is gone. A person's message that runs the task again reads as running.
func TestTheDeadlineStopSaysSo(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleWithCommand(1)
	h.advance(cfg.TimeLimit)
	h.parkSweep(id)
	h.parkSweep(id)
	got := h.get(id)
	if n := h.notes(id, cutNote); n != 1 {
		t.Fatalf("%d notes %q, want one", n, cutNote)
	}
	if line, want := domain.ThreadLine(got, domain.ThreadFacts{}), "Stopped at its time limit with a command still running: a mention of @moor here starts its Boxes again"; line != want {
		t.Errorf("status line %q, want %q", line, want)
	}
	h.command(id, 1, domain.CommandGone, 0)
	if owed := owedLines(h.get(id)); len(owed) != 0 {
		t.Errorf("the deadline stop owes the agent %q, want nothing", owed)
	}
	h.ok(h.svc.Steer(h.ctx(), id))
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	h.ok(h.report(id, task.Report{Kind: task.Working, Turn: 1}))
	h.turn(id, 2)
	if line := domain.ThreadLine(h.get(id), domain.ThreadFacts{}); line != "Idle: mention @moor here to continue" {
		t.Errorf("status line after the next turn %q, want idle", line)
	}
}

// The end of the tasks an agent started is not a person's input, so it leaves the run's deadline where it was.
func TestTheEndOfStartedTasksKeepsTheRunDeadline(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	until := h.get(id).RunUntil
	h.advance(cfg.TimeLimit / 4)
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	h.advance(cfg.TimeLimit / 4)
	h.ok(h.report(id, task.Report{Kind: task.StartsEnded}))
	if got := h.get(id); got.State != domain.Running || !got.RunUntil.Equal(until) {
		t.Fatalf("after its started tasks ended: %s with run deadline %v, want running with %v", got.State, got.RunUntil, until)
	}
}
