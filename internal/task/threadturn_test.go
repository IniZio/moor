package task_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// lastReason is the reason of the task's newest state row.
func (h *harness) lastReason(id domain.TaskID) string {
	rows := h.mem.Events(id)
	for i := len(rows) - 1; i >= 0; i-- {
		var d domain.StateData
		if rows[i].Kind == domain.KindState && json.Unmarshal(rows[i].Data, &d) == nil {
			return d.Reason
		}
	}
	return ""
}

// idleThread is a thread's task whose agent worked and ended turn 1.
func (h *harness) idleThread() domain.TaskID {
	h.t.Helper()
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	h.turn(id, 1)
	return id
}

// A message that begins no turn, such as a slash command, runs an idle thread only until TurnBeginsWithin passes with no
// working line: then it is idle again with its park time, for a reason of its own, and ten minutes on it gives up its slot.
func TestAMessageThatBeginsNoTurnLeavesTheThreadIdleOnceItsTimePasses(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.ok(h.svc.Steer(h.ctx(), id))
	h.advance(domain.TurnBeginsWithin - 1)
	h.sweep(id)
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s just before the time passes, want running", got)
	}
	h.advance(1)
	h.sweep(id)
	if why := h.idleHolding(id); why != "" || h.lastReason(id) != domain.ReasonNoTurn {
		t.Fatalf("once the time passed: %s, reason %q; want idle for %q", why, h.lastReason(id), domain.ReasonNoTurn)
	}
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if got := h.get(id); got.Awaits != domain.AwaitsIdleParked || !got.HoldsNoSlot() {
		t.Fatalf("ten minutes on the task awaits %q, holds no slot %v; want it parked", got.Awaits, got.HoldsNoSlot())
	}
}

// A working line inside the time keeps the task running past it, and so does a dialog the agent shows.
func TestAWorkingLineOrADialogInsideTheTimeKeepsTheThreadRunning(t *testing.T) {
	t.Parallel()
	for name, heard := range map[string]func(*harness, domain.TaskID){
		"working": func(h *harness, id domain.TaskID) { h.works(id, 1) },
		"dialog": func(h *harness, id domain.TaskID) {
			h.ok(h.report(id, task.Report{Kind: task.Blocked, Text: "Allow this command?"}))
		},
	} {
		h := newHarness(t)
		id := h.idleThread()
		h.ok(h.svc.Steer(h.ctx(), id))
		h.advance(domain.TurnBeginsWithin / 2)
		heard(h, id)
		h.advance(2 * domain.TurnBeginsWithin)
		h.sweep(id)
		if got := h.get(id).State; got != domain.Running {
			t.Errorf("%s: task is %s past the time, want running", name, got)
		}
	}
}

// A turn too short to be heard working ends with the task idle at its end, and the time the message started does nothing
// after it: the park time counts from the turn's end.
func TestAShortTurnIdlesTheThreadAndTheStaleTimeDoesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.ok(h.svc.Steer(h.ctx(), id))
	h.advance(domain.TurnBeginsWithin / 2)
	h.turn(id, 2)
	ended := h.clock.Now()
	h.advance(domain.TurnBeginsWithin)
	h.sweep(id)
	got := h.get(id)
	if why := h.idleHolding(id); why != "" || h.lastReason(id) != domain.ReasonIdle || !got.IdleUntil.Equal(ended.Add(domain.ParkAfter)) {
		t.Fatalf("after the short turn: %s, reason %q, park at %v; want idle for %q, park at %v", why, h.lastReason(id), got.IdleUntil, domain.ReasonIdle, ended.Add(domain.ParkAfter))
	}
}

// The time starts when the line goes in, not when the message came: a parked thread woken by a message waits nine minutes
// for its slot and is not expired when the slot is back, and the line typed then starts the time again.
func TestTheTimeStartsWhenTheLineGoesInNotWhenTheMessageCame(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.advance(domain.ParkAfter)
	h.sweep(id)
	h.ok(h.svc.Steer(h.ctx(), id))
	h.advance(9 * domain.ParkAfter / 10)
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	h.sweep(id)
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s when its slot is back, want running", got)
	}
	h.advance(domain.TurnBeginsWithin - 1)
	h.ok(h.report(id, task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseLineOut, "line-a")}))
	h.advance(domain.TurnBeginsWithin - 1)
	h.sweep(id)
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("task is %s inside the time after its line went in, want running", got)
	}
	h.advance(1)
	h.sweep(id)
	if why := h.idleHolding(id); why != "" {
		t.Fatalf("once the time after the line passed: %s", why)
	}
}

// A publish from a thread that gave up its slot while idle is refused with words that tell the agent to publish again once
// the slot is back, and asks for the slot; the publish after the slot is back is taken.
func TestAPublishFromAParkedIdleThreadAsksForTheSlotAndSaysToPublishAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.idleThread()
	h.advance(domain.ParkAfter)
	h.sweep(id)
	_, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"})
	if !errors.Is(err, domain.ErrIdleSlotGivenUp) || !strings.Contains(err.Error(), "publish again") {
		t.Fatalf("publish from the parked idle task: %v, want the refusal that says to publish again", err)
	}
	if got := h.get(id); !got.WantsSlot() {
		t.Fatalf("task awaits %q after the refused publish, want it waiting for its slot", got.Awaits)
	}
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	h.publish(id, "d1")
	if got := h.get(id); got.State != domain.Running || got.Version == 0 {
		t.Fatalf("task is %s after the publish with its slot back, want running", got.State)
	}
}
