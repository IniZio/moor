package task_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func (h *harness) turnEnded(id domain.TaskID) task.Outcome {
	h.t.Helper()
	return h.ok(h.report(id, task.Report{Kind: task.TurnEnded}))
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

func TestATurnThatEndsWithoutAPublishAfterAReopenReturnsTheTaskToDone(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		t.Run(flow.String(), func(t *testing.T) { reopenThenTurnEnds(newHarness(t), flow) })
	}
}

func reopenThenTurnEnds(h *harness, flow domain.Flow) {
	h.t.Helper()
	id := h.reach(flow, domain.Done)
	h.advance(time.Hour)
	h.ok(h.svc.Steer(h.ctx(), id))
	h.advance(10 * time.Minute)
	if out := h.turnEnded(id); len(out.Effects) != 0 {
		h.t.Fatalf("a turn end owes nothing, got %+v", out.Effects)
	}
	got := h.get(id)
	if got.State != domain.Done || got.KeepUntil != h.clock.Now().Add(cfg.KeepWindow) || got.EndedAt != h.clock.Now() {
		h.t.Fatalf("task = %+v, want done with its keep window started again", got)
	}
	if d := lastState(h, id); d.From != "running" || d.Reason != "answered in the session; no new version" {
		h.t.Fatalf("state row = %+v", d)
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 1 {
		h.t.Fatalf("versions = %d, want the one result kept", len(vs))
	}
	n := len(h.mem.Events(id))
	if h.turnEnded(id); len(h.mem.Events(id)) != n {
		h.t.Fatal("a repeated turn end wrote again")
	}
}

func TestATurnEndLeavesAFirstRunAndAReviewWaitRunning(t *testing.T) {
	h := newHarness(t)
	first := h.reach(domain.Plain, domain.Running)
	review := h.start(domain.Plain, "check it again")
	h.running(review)
	h.publish(review, "d1")
	for _, id := range []domain.TaskID{first, review} {
		before := h.get(id)
		h.turnEnded(id)
		if got := h.get(id); got.State != domain.Running || got.Version != before.Version {
			t.Errorf("%s: %s, want running and unwritten", id, got.State)
		}
	}
}

func TestAPublishAfterAReopenStillGoesTheNormalWay(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Done)
	h.ok(h.svc.Steer(h.ctx(), id))
	wantEffect(t, h.publish(id, "d2"), task.Deliver, 2)
	if got := h.get(id).State; got != domain.Delivering {
		t.Fatalf("state = %s, want delivering", got)
	}
}
