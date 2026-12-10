package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const down = "GitHub answered 503"

func (h *harness) unposted() domain.TaskID {
	h.t.Helper()
	id := h.reach(domain.Answering, domain.Delivering)
	h.turnEnded(id, 1)
	h.ok(h.svc.AnswerFailed(h.ctx(), id, 1, down))
	return id
}

func (h *harness) wantUnposted(id domain.TaskID) {
	h.t.Helper()
	if got := h.get(id); got.State != domain.Failed || got.Failure != "the comment could not be posted: GitHub answered 503" {
		h.t.Errorf("%s with failure %q", got.State, got.Failure)
	}
}

func TestAnAnswerThatFailsAfterTheAgentIsDoneEndsTheTaskWithThePlainReason(t *testing.T) {
	for name, over := range map[string]func(*harness, domain.TaskID){
		"its turn ended":    func(h *harness, id domain.TaskID) { h.turnEnded(id, 1) },
		"its session ended": func(h *harness, id domain.TaskID) { h.ok(h.report(id, task.Report{Kind: task.HarnessExited})) },
		"its time is up":    func(h *harness, _ domain.TaskID) { h.advance(cfg.TimeLimit) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			id := h.reach(domain.Answering, domain.Delivering)
			over(h, id)
			if got := h.get(id).State; got != domain.Delivering {
				t.Fatalf("%s before the delivery failed, want delivering", got)
			}
			h.ok(h.svc.AnswerFailed(h.ctx(), id, 1, down))
			h.wantUnposted(id)
			if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 1 {
				t.Errorf("%d versions, want the result kept", len(vs))
			}
		})
	}
}

func TestAnAgentThatWorksAgainIsNotCutOffByAFailedAnswer(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Delivering)
	h.turnEnded(id, 1)
	h.ok(h.report(id, task.Report{Kind: task.Working}))
	if again := h.ok(h.report(id, task.Report{Kind: task.Working})); len(again.Events) != 0 {
		t.Errorf("a repeated working line wrote %v", kinds(again.Events))
	}
	h.ok(h.svc.AnswerFailed(h.ctx(), id, 1, down))
	if got := h.get(id).State; got != domain.Delivering {
		t.Fatalf("%s while the agent works, want delivering", got)
	}
	h.turnEnded(id, 2)
	wantEffect(t, h.ok(h.svc.OwedDelivery(h.ctx(), id)), task.Deliver, 1)
}

func TestADeliveryIsOwedToTheSweepOnlyOnceTheAgentIsDone(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Delivering)
	if out := h.ok(h.svc.OwedDelivery(h.ctx(), id)); len(out.Effects) != 0 {
		t.Fatalf("while the agent works: %+v", out.Effects)
	}
	h.turnEnded(id, 1)
	wantEffect(t, h.ok(h.svc.OwedDelivery(h.ctx(), id)), task.Deliver, 1)
	h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Target: "pr", ExternalID: "c1", Version: 1}))
	if out := h.ok(h.svc.OwedDelivery(h.ctx(), id)); len(out.Effects) != 0 {
		t.Fatalf("after the delivery: %+v", out.Effects)
	}
}

func TestAVersionAcceptedAsTheAgentStoppedIsOwedToTheSweep(t *testing.T) {
	for name, r := range map[string]task.Report{
		"session ended": {Kind: task.HarnessExited},
		"turn failed":   {Kind: task.TurnEnded, Turn: 1, Text: "lost the connection"},
	} {
		h := newHarness(t)
		id := h.start(domain.Answering, "check it")
		h.running(id)
		h.publish(id, "d1")
		h.ok(h.report(id, r))
		if out := h.ok(h.svc.OwedDelivery(h.ctx(), id)); len(out.Effects) != 1 {
			t.Errorf("%s: effects %+v, want the delivery nobody made", name, out.Effects)
		}
	}
}

func TestAnUnpostedAnswerPostedLaterMakesTheTaskDone(t *testing.T) {
	h := newHarness(t)
	id := h.unposted()
	before := h.get(id)
	h.advance(time.Hour)
	wantEffect(t, h.ok(h.svc.Repost(h.ctx(), id)), task.Deliver, 1)
	in := task.DeliveredInput{Target: "pr", ExternalID: "c1", Version: 1}
	h.ok(h.svc.Delivered(h.ctx(), id, in))
	got := h.get(id)
	if got.State != domain.Done || got.Failure != "" || got.KeepUntil != before.KeepUntil {
		t.Errorf("%s with failure %q, kept until %s, want done and kept until %s", got.State, got.Failure, got.KeepUntil, before.KeepUntil)
	}
	if again := h.ok(h.svc.Delivered(h.ctx(), id, in)); len(again.Events) != 0 {
		t.Errorf("a repeat wrote %v", kinds(again.Events))
	}
}

func TestOnlyTheNewestRunsUnpostedAnswerIsPostedAgain(t *testing.T) {
	h := newHarness(t)
	old := h.unposted()
	newer := h.id("newer")
	h.ok(h.svc.StartByEvent(h.ctx(), h.newerIn(newer, old, "rev-2")))
	h.slot(newer)
	timedOut := h.start(domain.Answering, "check it")
	h.running(timedOut)
	h.publish(timedOut, "d1")
	h.advance(2 * cfg.TimeLimit)
	h.ok(h.svc.TimeLimit(h.ctx(), timedOut))
	for name, id := range map[string]domain.TaskID{
		"a newer run started": old, "it failed for another reason": timedOut,
		"it is done": h.reach(domain.Answering, domain.Done), "it still delivers": h.reach(domain.Answering, domain.Delivering),
	} {
		if err := errOf(h.svc.Repost(h.ctx(), id)); !refused(err) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	if err := errOf(h.svc.Delivered(h.ctx(), timedOut, task.DeliveredInput{Version: 1})); !refused(err) {
		t.Errorf("a delivery of a task that ran out of time: %v, want a refusal", err)
	}
}
