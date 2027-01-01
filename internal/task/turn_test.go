package task_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// turnEnded is the session line that says the agent's turn number turn ended.
func (h *harness) turnEnded(id domain.TaskID, turn int64) task.Outcome {
	h.t.Helper()
	return h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: turn}))
}

// reopen types into a done task and has its agent start a turn on it, which reopens the task.
func (h *harness) reopen(id domain.TaskID) task.Outcome {
	h.t.Helper()
	h.ok(h.svc.Steer(h.ctx(), id))
	return h.ok(h.report(id, task.Report{Kind: task.Working}))
}

func lastState(h *harness, id domain.TaskID) domain.StateData {
	h.t.Helper()
	var d domain.StateData
	for _, r := range h.mem.Events(id) {
		if r.Kind == domain.KindState {
			if err := json.Unmarshal(r.Data, &d); err != nil {
				h.t.Fatal(err)
			}
		}
	}
	return d
}

// doneAfterTurn reaches done in the flow with the first turn's end heard, as a real first run does.
func (h *harness) doneAfterTurn(flow domain.Flow) domain.TaskID {
	h.t.Helper()
	id := h.reach(flow, domain.Done)
	h.turnEnded(id, 1)
	return id
}

func TestATurnThatEndsWithoutAPublishAfterAReopenReturnsTheTaskToDone(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		t.Run(flow.String(), func(t *testing.T) { reopenThenTurnEnds(newHarness(t), flow) })
	}
}

func reopenThenTurnEnds(h *harness, flow domain.Flow) {
	h.t.Helper()
	id := h.doneAfterTurn(flow)
	h.advance(time.Hour)
	h.reopen(id)
	h.advance(10 * time.Minute)
	if out := h.turnEnded(id, 2); len(out.Effects) != 0 {
		h.t.Fatalf("a turn end owes nothing, got %+v", out.Effects)
	}
	got := h.get(id)
	if got.State != domain.Done || got.KeepUntil != h.clock.Now().Add(cfg.KeepWindow) || got.EndedAt != h.clock.Now() {
		h.t.Fatalf("task = %+v, want done with its keep window started again", got)
	}
	if d := lastState(h, id); d.From != "running" || d.Reason != domain.ReasonAnsweredInSession {
		h.t.Fatalf("state row = %+v", d)
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 1 {
		h.t.Fatalf("versions = %d, want the one result kept", len(vs))
	}
	n := len(h.mem.Events(id))
	if h.turnEnded(id, 2); len(h.mem.Events(id)) != n {
		h.t.Fatal("a repeated turn end wrote again")
	}
}

func TestTheTurnEndHeardBeforeASteerDoesNotEndTheReopen(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	h.reopen(id)
	before := h.get(id)
	if h.turnEnded(id, 1); h.get(id).State != domain.Running || h.get(id).Version != before.Version {
		t.Fatalf("the old line again: %s, want running and unwritten", h.get(id).State)
	}
}

func TestAWorkingLineAfterAnEndLeavesTheTaskDone(t *testing.T) {
	h := newHarness(t)
	ended := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.End(h.ctx(), ended))
	reopened := h.doneAfterTurn(domain.Plain)
	h.reopen(reopened)
	h.advance(time.Minute)
	h.ok(h.svc.End(h.ctx(), reopened))
	for _, id := range []domain.TaskID{ended, reopened} {
		h.advance(time.Minute)
		before := h.get(id)
		if h.ok(h.report(id, task.Report{Kind: task.Working})); !reflect.DeepEqual(h.get(id), before) {
			t.Errorf("%s: %s after the old turn's working line, want it done and unwritten", id, h.get(id).State)
		}
	}
	if got := h.reopen(reopened).Task.State; got != domain.Running {
		t.Fatalf("a message after the end: %s, want running", got)
	}
}

func TestAnAgentWorkingOnADoneTaskPastItsKeepWindowLeavesItDone(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	h.advance(cfg.KeepWindow)
	before := h.get(id)
	if h.ok(h.report(id, task.Report{Kind: task.Working})); !reflect.DeepEqual(h.get(id), before) {
		t.Fatalf("task = %+v, want it done and unwritten", h.get(id))
	}
}

func TestATurnEndLeavesAFirstRunAndAReviewWaitRunning(t *testing.T) {
	h := newHarness(t)
	first := h.reach(domain.Plain, domain.Running)
	review := h.start(domain.Plain, "check it again")
	h.running(review)
	h.publish(review, "d1")
	for _, id := range []domain.TaskID{first, review} {
		h.turnEnded(id, 1)
		if got := h.get(id).State; got != domain.Running {
			t.Errorf("%s: %s, want running", id, got)
		}
	}
}

func TestAPublishAfterAReopenGoesTheNormalWay(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	h.reopen(id)
	h.publish(id, "d2")
	if got := h.get(id).State; got != domain.Running {
		t.Errorf("plain: %s after the publish, want running", got)
	}
	h.turnEnded(id, 2)
	if got := h.get(id).State; got != domain.Done {
		t.Errorf("plain: %s after the turn end, want done", got)
	}

	h = newHarness(t)
	id = h.doneAfterTurn(domain.Answering)
	h.reopen(id)
	h.publish(id, "d2")
	after := h.get(id)
	h.turnEnded(id, 2)
	if got := h.get(id); got.State != domain.Delivering || after.State != domain.Delivering || got.KeepUntil != after.KeepUntil {
		t.Errorf("answering: %s then %s after the turn end, want delivering throughout", after.State, got.State)
	}
}

func TestAPublishToADoneTaskIsANewVersion(t *testing.T) {
	for flow, want := range map[domain.Flow]domain.State{domain.Plain: domain.Done, domain.Answering: domain.Delivering} {
		h := newHarness(t)
		id := h.doneAfterTurn(flow)
		out := h.publish(id, "d2")
		if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 2 || h.get(id).State != want {
			t.Errorf("%s: %d versions, %s; want 2 and %s", flow, len(vs), h.get(id).State, want)
		}
		if flow == domain.Answering {
			wantEffect(t, out, task.Deliver, 2)
		}
	}
}

func TestAnErrorTurnOnAFirstRunWithNothingPublishedFailsTheTaskWithTheAgentsReason(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		h := newHarness(t)
		id := h.reach(flow, domain.Running)
		reason := "This session stopped unexpectedly. Send your message again to continue."
		h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1, Text: reason}))
		got := h.get(id)
		if got.State != domain.Failed || got.Failure != "agent stopped: "+reason {
			t.Errorf("%s: %s with failure %q, want failed with the agent's reason", flow, got.State, got.Failure)
		}
	}
}

func TestAnErrorTurnOnAFirstRunIsNotedBeforeItFails(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1, Text: "lost the connection"}))
	n := len(h.mem.Events(id))
	if has, _ := h.mem.HasNote(h.ctx(), id, domain.NoteText(domain.PhaseTurn, "1, lost the connection")); !has {
		t.Fatal("no turn note")
	}
	h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1, Text: "lost the connection"}))
	if len(h.mem.Events(id)) != n || h.get(id).State != domain.Failed {
		t.Fatal("a repeated error turn wrote again")
	}
}

func TestAnErrorTurnWhileTheFirstVersionWaitsForItsReviewAcceptsIt(t *testing.T) {
	cases := []struct {
		flow  domain.Flow
		state domain.State
		fx    int
	}{
		{domain.Plain, domain.Done, 0},
		{domain.Evented, domain.Done, 0},
		{domain.Answering, domain.Delivering, 1},
	}
	for _, c := range cases {
		t.Run(c.flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.start(c.flow, "check it")
			h.running(id)
			h.publish(id, "d1")
			out := h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1, Text: "lost the connection"}))
			if got := h.get(id).State; got != c.state || len(out.Effects) != c.fx {
				t.Fatalf("state %s, effects %+v", got, out.Effects)
			}
			if again := h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1, Text: "lost the connection"})); len(again.Events) != 0 {
				t.Errorf("a repeated error turn wrote %v", kinds(again.Events))
			}
		})
	}
}

func TestACleanTurnWhileTheFirstVersionWaitsForItsReviewKeepsItRunning(t *testing.T) {
	h := newHarness(t)
	id := h.start(domain.Plain, "check it")
	h.running(id)
	h.publish(id, "d1")
	h.ok(h.report(id, task.Report{Kind: task.TurnEnded, Turn: 1}))
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("state %s, want running", got)
	}
}

// states lists the task's state rows as from>to.
func states(h *harness, id domain.TaskID) []string {
	h.t.Helper()
	var out []string
	for _, r := range h.mem.Events(id) {
		var d domain.StateData
		if r.Kind == domain.KindState && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, d.From+">"+d.To)
		}
	}
	return out
}

func TestAnInputToADoneTaskReopensItAndItsTurnEndEndsItAgain(t *testing.T) {
	for name, heard := range map[string]func(h *harness, id domain.TaskID){
		"turn end": func(h *harness, id domain.TaskID) { h.turnEnded(id, 2) },
		"publish then turn end": func(h *harness, id domain.TaskID) {
			h.publish(id, "d2")
			if got := h.get(id).State; got != domain.Running {
				t.Errorf("%s right after the publish, want running", got)
			}
			h.turnEnded(id, 2)
		},
	} {
		h := newHarness(t)
		id := h.doneAfterTurn(domain.Plain)
		h.advance(time.Minute)
		h.ok(h.svc.Steer(h.ctx(), id))
		heard(h, id)
		got := states(h, id)
		// A publish while running is its own running>running row, as on a thread.
		moved := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s == "running>running" })
		if h.get(id).State != domain.Done || len(moved) < 2 || moved[len(moved)-2] != "done>running" || moved[len(moved)-1] != "running>done" {
			t.Errorf("%s: %s with states %v, want reopened and done again", name, h.get(id).State, got)
		}
	}
}

func TestAPublishToADoneTaskNobodyTypedToLeavesItDone(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	before := len(states(h, id))
	h.publish(id, "d2")
	if got := states(h, id); h.get(id).State != domain.Done || slices.Contains(got[before:], "done>running") {
		t.Fatalf("states %v, want no reopen", got)
	}
}

func TestAFreePromptWhoseAgentWorkedOnAfterATurnIsDoneOnceItsNextTurnEndsAndItIdles(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.turnEnded(id, 1)
	h.ok(h.report(id, task.Report{Kind: task.Working}))
	if got := h.get(id).IdleUntil; !got.IsZero() {
		t.Fatalf("idle until %v while the agent works again", got)
	}
	h.turnEnded(id, 2)
	if got, want := h.get(id).IdleUntil, h.clock.Now().Add(domain.IdleDone); !got.Equal(want) {
		t.Fatalf("idle until %v after the next turn's end, want %v", got, want)
	}
	h.advance(domain.IdleDone)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.State != domain.Done || lastState(h, id).Reason != domain.ReasonIdleDone {
		t.Fatalf("%s with %+v, want done as idle", got.State, lastState(h, id))
	}
}
