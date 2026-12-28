package task_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// tool is the agent's log telling a call of Bash, number n, in progress.
func (h *harness) tool(id domain.TaskID, n int) {
	h.t.Helper()
	b, err := json.Marshal(domain.ToolData{ID: fmt.Sprintf("toolu_%d", n), Name: "Bash", Status: domain.ToolInProgress, Started: h.clock.Now()})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok(h.svc.RecordTranscript(h.ctx(), id, []domain.TranscriptRow{{Kind: domain.KindTool, Data: b}}))
}

// worksFor has the agent's log tell a tool call every 30 seconds for d, and sweeps the task after each.
func (h *harness) worksFor(id domain.TaskID, d time.Duration) {
	h.t.Helper()
	for i := 0; time.Duration(i)*30*time.Second < d; i++ {
		h.advance(30 * time.Second)
		h.tool(id, i)
		if got := h.sweep(id); got != domain.Running {
			h.t.Fatalf("task is %s %v after the wake with its agent at work, want running", got, time.Duration(i+1)*30*time.Second)
		}
	}
}

// An agent whose own session began a turn while its thread had given up the slot, as a background command that failed
// when its Box stopped does, works on after the message and the slot back with no new working report. Its thread runs
// as long as it works and idles at the end of that turn.
func TestAThreadWhoseAgentBeganItsTurnBeforeTheWakeRunsUntilThatTurnEnds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.advance(domain.ParkAfter)
	h.sweep(id)
	h.works(id, 1)
	h.ok(h.svc.Steer(h.ctx(), id))
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	h.ok(h.report(id, task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseLineOut, "slot-back-1-9")}))
	h.worksFor(id, 5*time.Minute)
	h.advance(domain.ParkAfter)
	if got := h.sweep(id); got != domain.Running {
		t.Fatalf("task is %s while its agent's turn runs on quietly, want running", got)
	}
	h.turn(id, 2)
	if why := h.idleHolding(id); why != "" || h.lastReason(id) != domain.ReasonIdle {
		t.Fatalf("after the turn's end: %s, reason %q; want idle for %q", why, h.lastReason(id), domain.ReasonIdle)
	}
}

// A woken thread whose agent's log tells tool calls runs while they come, though no working report came, and is idle again
// TurnBeginsWithin after the last of them, not after the message.
func TestAWokenThreadRunsWhileItsLogTellsWorkAndIdlesTheTimeAfterTheLastRow(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.ok(h.svc.Steer(h.ctx(), id))
	h.worksFor(id, 5*time.Minute)
	h.advance(domain.TurnBeginsWithin - 1)
	if got := h.sweep(id); got != domain.Running {
		t.Fatalf("task is %s inside the time after the last row, want running", got)
	}
	h.advance(1)
	h.sweep(id)
	if why := h.idleHolding(id); why != "" || h.lastReason(id) != domain.ReasonNoTurn {
		t.Fatalf("once the time after the last row passed: %s, reason %q; want idle for %q", why, h.lastReason(id), domain.ReasonNoTurn)
	}
}
