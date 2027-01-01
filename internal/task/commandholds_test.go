package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// command reports what task id's runner told of exec n of Box main.
func (h *harness) command(id domain.TaskID, n int, phase domain.CommandPhase, code int) {
	h.t.Helper()
	h.ok(h.report(id, task.Report{Kind: task.CommandHeard, Command: domain.Command{Box: domain.MainBox, N: n, Phase: phase, Code: code}}))
}

// idleWithCommand is a thread's task whose agent started exec n in its main Box, which outlived its call, and ended its turn.
func (h *harness) idleWithCommand(n int) domain.TaskID {
	h.t.Helper()
	id := h.reach(domain.Threaded, domain.Running)
	h.command(id, n, domain.CommandRunning, 0)
	h.turn(id, 1)
	return id
}

func (h *harness) parkSweep(id domain.TaskID) domain.Task {
	h.t.Helper()
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	return h.get(id)
}

// commandCycle is one round of an agent that starts exec n, ends its turn, and is told of the end a while later, which
// begins its next turn on the run deadline until. It is the time the task parked instead, zero while it did not.
func (h *harness) commandCycle(id domain.TaskID, n int, until time.Time) time.Time {
	h.t.Helper()
	h.command(id, n, domain.CommandRunning, 0)
	h.turn(id, int64(n))
	h.advance(cfg.TimeLimit / 5)
	if got := h.parkSweep(id); got.Awaits == domain.AwaitsIdleParked {
		return h.clock.Now()
	}
	h.command(id, n, domain.CommandEnded, 0)
	h.ok(h.report(id, task.Report{Kind: task.CommandTold, Command: domain.Command{Box: domain.MainBox, N: n}}))
	h.ok(h.report(id, task.Report{Kind: task.Working, Turn: int64(n)}))
	if got := h.get(id); got.State != domain.Running || !got.RunUntil.Equal(until) {
		h.t.Fatalf("agent told of exec %d: task %s with run deadline %v, want running with %v", n, got.State, got.RunUntil, until)
	}
	return time.Time{}
}

func owedLines(t domain.Task) []string {
	var out []string
	for _, c := range t.OwedCommands() {
		out = append(out, c.Line())
	}
	return out
}

// A command that runs on after the agent's turn keeps the thread's slot and Boxes past ParkAfter. Its end is owed to the
// agent once, however often and on however many replicas it is heard, and the task parks ParkAfter after that end.
func TestARunningCommandHoldsTheSlotAndItsEndIsToldOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleWithCommand(3)
	h.advance(2 * domain.ParkAfter)
	got := h.parkSweep(id)
	if got.Awaits != domain.AwaitsIdle {
		t.Fatalf("task with a running command waits %q after twice ParkAfter, want it idle with its slot", got.Awaits)
	}
	if line := domain.ThreadLine(got, domain.ThreadFacts{}); line != "Running a command in its Box" {
		t.Errorf("status line %q, want it to say a command runs", line)
	}
	other := task.New(h.mem, h.clock, cfg)
	h.command(id, 3, domain.CommandEnded, 2)
	h.command(id, 3, domain.CommandEnded, 2)
	end := task.Report{Kind: task.CommandHeard, Run: h.get(id).Run, Runner: "r1", Command: domain.Command{Box: domain.MainBox, N: 3, Phase: domain.CommandEnded, Code: 2}}
	h.ok(other.Report(h.ctx(), id, end))
	h.command(id, 3, domain.CommandGone, 0)
	h.command(id, 3, domain.CommandRunning, 0)
	want := "moor: exec 3 in Box main ended with exit code 2. box_exec's wait returns its output."
	if lines := owedLines(h.get(id)); len(lines) != 1 || lines[0] != want {
		t.Fatalf("owed lines %q, want one: %q", lines, want)
	}
	told := task.Report{Kind: task.CommandTold, Command: domain.Command{Box: domain.MainBox, N: 3}}
	h.ok(h.report(id, told))
	h.ok(h.report(id, told))
	if lines, n := owedLines(h.get(id)), h.notes(id, "line out: exec-ended@1/main/3"); len(lines) != 0 || n != 1 {
		t.Fatalf("after the line went out twice: owed %q, %d line-out rows; want none owed and one row", lines, n)
	}
	if line := domain.ThreadLine(h.get(id), domain.ThreadFacts{}); line != "Idle: mention @moor here to continue" {
		t.Errorf("status line after the end %q, want idle", line)
	}
	h.advance(domain.ParkAfter - time.Second)
	if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdle {
		t.Fatalf("task parked %v after its command ended, before ParkAfter", domain.ParkAfter-time.Second)
	}
	h.advance(time.Second)
	if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdleParked {
		t.Fatalf("task waits %q ParkAfter after its command ended, want it parked", got.Awaits)
	}
}

// A kill, or a Box that died, ends the hold at once, and the agent is told in moor's own words.
func TestAKilledOrGoneCommandEndsTheHold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		phase domain.CommandPhase
		want  string
	}{
		{domain.CommandKilled, "moor: exec 1 in Box main was stopped. box_exec's wait returns its output."},
		{domain.CommandGone, "moor: exec 1 in Box main is gone. box_exec's wait returns its output."},
	} {
		h := newHarness(t)
		id := h.idleWithCommand(1)
		h.advance(time.Hour / 2)
		h.command(id, 1, c.phase, 137)
		if lines := owedLines(h.get(id)); len(lines) != 1 || lines[0] != c.want {
			t.Errorf("%s: owed %q, want %q", c.phase, lines, c.want)
		}
		h.advance(domain.ParkAfter)
		if got := h.parkSweep(id); got.Awaits != domain.AwaitsIdleParked {
			t.Errorf("%s: task waits %q ParkAfter after the end, want it parked", c.phase, got.Awaits)
		}
	}
}

// When the link to the runner drops, a running command holds nothing: the task parks ParkAfter after the drop, unless a
// watch that opens again says the command still runs.
func TestALostLinkStartsTheParkClockUntilTheWatchSaysTheCommandRuns(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dropped := h.idleWithCommand(1)
	back := h.idleWithCommand(1)
	h.advance(time.Hour / 2)
	for _, id := range []domain.TaskID{dropped, back} {
		h.ok(h.report(id, task.Report{Kind: task.CommandsLost}))
	}
	h.advance(domain.ParkAfter / 2)
	h.command(back, 1, domain.CommandRunning, 0)
	if got := h.parkSweep(dropped); got.Awaits != domain.AwaitsIdle {
		t.Fatalf("task parked %v after its link dropped, before ParkAfter", domain.ParkAfter/2)
	}
	h.advance(domain.ParkAfter / 2)
	if got := h.parkSweep(dropped); got.Awaits != domain.AwaitsIdleParked {
		t.Errorf("task waits %q ParkAfter after its link dropped, want it parked", got.Awaits)
	}
	if got := h.parkSweep(back); got.Awaits != domain.AwaitsIdle {
		t.Errorf("task whose watch said its command runs again waits %q, want it idle with its slot", got.Awaits)
	}
	if owed := owedLines(h.get(dropped)); len(owed) != 0 {
		t.Errorf("a lost link owes the agent %q, want nothing", owed)
	}
}

// An agent that starts a new long command each time it is told one ended, with no person present, keeps the slot no later
// than the run's deadline: its own turns do not move it, and the task parks then with the command still running.
func TestARunDeadlineStopsAnAgentThatKeepsStartingCommands(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	until := h.get(id).RunUntil
	if until.IsZero() {
		t.Fatal("a running task has no run deadline")
	}
	parkedAt := time.Time{}
	for n := 1; parkedAt.IsZero(); n++ {
		if n > 20 {
			t.Fatal("the agent kept its slot through 20 commands")
		}
		parkedAt = h.commandCycle(id, n, until)
	}
	if parkedAt.Before(until) || parkedAt.After(until.Add(cfg.TimeLimit/5)) {
		t.Errorf("parked at %v, want it at the first sweep past the run deadline %v", parkedAt, until)
	}
	h.command(id, 99, domain.CommandGone, 0)
	if owed := owedLines(h.get(id)); len(owed) != 0 {
		t.Errorf("a parked task owes its agent %q, want nothing: moor stopped the Box", owed)
	}
}

// A task with no running command parks as before, whatever it waits for: a runner too old to tell commands is such a one.
// A person's wait with a command running keeps its slot, as an idle one does.
func TestATaskWithNoRunningCommandParksAsBefore(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	idle := h.reach(domain.Threaded, domain.Running)
	h.turn(idle, 1)
	asking, holding := h.reach(domain.Threaded, domain.Running), h.reach(domain.Threaded, domain.Running)
	h.command(holding, 1, domain.CommandRunning, 0)
	for _, id := range []domain.TaskID{asking, holding} {
		h.ok(h.svc.Asked(h.ctx(), id))
		h.turn(id, 1)
	}
	h.advance(domain.ParkAfter)
	if got := h.parkSweep(idle); got.Awaits != domain.AwaitsIdleParked {
		t.Errorf("idle task with no command waits %q after ParkAfter, want it parked", got.Awaits)
	}
	if got := h.parkSweep(asking); got.Awaits != domain.AwaitsParked {
		t.Errorf("asking task with no command waits %q after ParkAfter, want it parked", got.Awaits)
	}
	if got := h.parkSweep(holding); got.Awaits != domain.AwaitsPerson {
		t.Errorf("asking task with a running command waits %q after ParkAfter, want it holding its slot", got.Awaits)
	}
}
