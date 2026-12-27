package task_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// arrival is one thing a thread's task hears after a line came in while its agent worked: the turn's end, the runner
// typing the line it held, or the agent working again.
type arrival struct {
	name string
	do   func(h *harness, id domain.TaskID)
}

var arrivals = []arrival{
	{"turn end", func(h *harness, id domain.TaskID) { h.turn(id, 1) }},
	{"line out", func(h *harness, id domain.TaskID) {
		h.ok(h.report(id, task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseLineOut, "line-also the footer")}))
	}},
	{"working", func(h *harness, id domain.TaskID) { h.ok(h.report(id, task.Report{Kind: task.Working})) }},
}

// orders are every order of the arrivals.
func orders() [][]arrival {
	var out [][]arrival
	for _, o := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		out = append(out, []arrival{arrivals[o[0]], arrivals[o[1]], arrivals[o[2]]})
	}
	return out
}

// A line a person writes while the agent of a thread's task works is held by the runner and typed once the turn ends.
// Whatever order the turn's end, the line going in and the agent's working are heard in, the task runs, takes the
// publish of its second turn, and idles with its park time set once that turn ends.
func TestALineHeldMidTurnRunsAThreadsTaskInEveryOrder(t *testing.T) {
	t.Parallel()
	for _, order := range orders() {
		var names []string
		for _, a := range order {
			names = append(names, a.name)
		}
		if why := driveOrder(newHarness(t), order); why != "" {
			t.Errorf("%s: %s", strings.Join(names, ", "), why)
		}
	}
}

// driveOrder has a running thread's task hear a line mid-turn and then the arrivals in order, and says what went wrong.
func driveOrder(h *harness, order []arrival) string {
	id := h.reach(domain.Threaded, domain.Running)
	said := line("mei", "also the footer")
	said.Held = domain.HeldScreen
	h.ok(h.svc.Hear(h.ctx(), id, said))
	for _, a := range order {
		a.do(h, id)
	}
	if got := h.get(id); got.State != domain.Running {
		return fmt.Sprintf("task is %s awaits %q, want running on the held line", got.State, got.Awaits)
	}
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d2", Digest: "d2"}); err != nil {
		return fmt.Sprintf("publish in the second turn: %v", err)
	}
	h.turn(id, 2)
	if got := h.get(id); !got.Idle() || got.HoldsNoSlot() || got.IdleUntil.IsZero() {
		return fmt.Sprintf("after the second turn %s awaits %q park at %v, want idle with its slot and a park time", got.State, got.Awaits, got.IdleUntil)
	}
	return ""
}
