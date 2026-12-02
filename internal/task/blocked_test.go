package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestABlockedAgentIsNotedWithItsScreenOnceAndClearedWhenItIsReady(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	screen := "Make auto mode your default permission mode?\n❯ Yes\nNo, keep bypass permissions"
	for i, step := range []struct {
		screen string
		rows   int
		held   bool
	}{
		{"", 0, false},
		{screen, 1, true},
		{screen, 0, true},
		{"", 1, false},
		{"", 0, false},
		{screen, 1, true},
	} {
		out := h.ok(h.report(id, task.Report{Kind: task.Blocked, Text: step.screen}))
		got, held, err := task.CurrentBlock(h.ctx(), h.mem, id)
		if len(out.Events) != step.rows || held != step.held || err != nil || (held && got != screen) {
			t.Fatalf("step %d: wrote %d rows, held %v with %q, %v; want %d rows, held %v", i, len(out.Events), held, got, err, step.rows, step.held)
		}
	}
	if h.get(id).State != domain.Running {
		t.Fatalf("a block moved the task to %s", h.get(id).State)
	}
}
