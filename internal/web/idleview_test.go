package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// An idle thread's task shows as live and idle on its list row and its page, never as a question; a task that asks still
// says Waiting.
func TestAnIdleThreadsTaskSaysIdleNotWaitingNorDone(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		awaits      domain.Awaits
		word, glyph string
		label, line string
	}{
		{domain.AwaitsIdle, "Idle", "asleep", "Idle", "claude is idle until a message · 3m"},
		{domain.AwaitsIdleParked, "Idle", "asleep", "Idle", "claude is idle until a message · 3m"},
		{domain.AwaitsPerson, "Waiting", "slot", "Waiting", "claude is waiting for your answer · 3m"},
	} {
		task := domain.Task{ID: "7", State: domain.Waiting, Awaits: c.awaits, InThread: true, CreatedAt: now}
		row := rowOf(domain.TaskListing{Task: task}, now, personNames{})
		v := runView{Row: row, Live: true, AgentRuns: true, Asking: task.WaitsForPerson(), Facts: factsView{Harness: "claude", Dur: "3m"}}
		if row.stateWord() != c.word || row.glyph() != c.glyph || stateLabel(task) != c.label || v.statusLine() != c.line {
			t.Errorf("%q: row %q %q, page %q %q; want %q %q, %q %q", c.awaits, row.stateWord(), row.glyph(), stateLabel(task), v.statusLine(), c.word, c.glyph, c.label, c.line)
		}
	}
}
