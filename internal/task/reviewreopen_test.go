package task_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// reviewDone is a task whose review turn ended with no new version, so its first version stood, and which is done.
func (h *harness) reviewDone(flow domain.Flow) domain.TaskID {
	h.t.Helper()
	id := h.reviewed(flow)
	h.turnEnded(id, 2)
	if flow == domain.Answering {
		h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Target: "pr", ExternalID: "c1", Version: 1}))
	}
	if got := h.get(id).State; got != domain.Done {
		h.t.Fatalf("state %s after the review, want done", got)
	}
	return id
}

// reopens are the two ways a person's message reopens a done task: typed into its kept session, or once its containers
// are gone, which starts a second run. Each gives the number of the turn that ends next.
var reopens = map[string]func(h *harness, id domain.TaskID) int64{
	"kept session": func(h *harness, id domain.TaskID) int64 {
		h.reopen(id)
		return 3
	},
	"second run": func(h *harness, id domain.TaskID) int64 {
		h.released(id)
		h.ok(h.svc.Reopen(h.ctx(), id, line("mia", "also add a test")))
		h.running(id)
		return 1
	},
}

// eachReopen runs check on a new harness for each flow and each way to reopen.
func eachReopen(t *testing.T, check func(h *harness, flow domain.Flow, reopen func(*harness, domain.TaskID) int64)) {
	t.Helper()
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		for name, reopen := range reopens {
			t.Run(flow.String()+" "+name, func(t *testing.T) { check(newHarness(t), flow, reopen) })
		}
	}
}

// wantAnswered asserts that the turn's end took the reopened task back to done, as answered in the session, owing nothing.
func wantAnswered(h *harness, id domain.TaskID, out task.Outcome) {
	h.t.Helper()
	if got := h.get(id).State; got != domain.Done || len(out.Effects) != 0 {
		h.t.Fatalf("state %s with effects %+v, want done with no delivery", got, out.Effects)
	}
	if d := lastState(h, id); d.From != "running" || d.Reason != domain.ReasonAnsweredInSession {
		h.t.Fatalf("state row %+v, want running to done answered in the session", d)
	}
}

// wantNoReview asserts that the review prompt is owed nothing on the task.
func wantNoReview(h *harness, id domain.TaskID) {
	h.t.Helper()
	if out := h.ok(h.svc.ReviewTurn(h.ctx(), id)); len(out.Effects) != 0 {
		h.t.Fatalf("the review turn of a reopened task owed %+v", out.Effects)
	}
}

func TestAReopenedReviewTaskWhoseTurnEndsWithNoNewVersionIsAnsweredInTheSession(t *testing.T) {
	eachReopen(t, func(h *harness, flow domain.Flow, reopen func(*harness, domain.TaskID) int64) {
		id := h.reviewDone(flow)
		turn := reopen(h, id)
		if got := h.get(id).State; got != domain.Running {
			h.t.Fatalf("state %s after the reopen, want running", got)
		}
		wantAnswered(h, id, h.turnEnded(id, turn))
	})
}

func TestAReopenedReviewTaskHearingTheReviewTurnEndAgainChangesNothing(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		t.Run(flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.reviewDone(flow)
			h.reopen(id)
			before, rows := h.get(id), len(h.mem.Events(id))
			out := h.turnEnded(id, 2)
			if got := h.get(id); !reflect.DeepEqual(got, before) || len(h.mem.Events(id)) != rows || len(out.Effects) != 0 {
				t.Fatalf("state %s, %d rows written, effects %+v; want the reopened task unchanged", got.State, len(h.mem.Events(id))-rows, out.Effects)
			}
		})
	}
}

// A reopened task's new version goes the normal way: only a first version waits for a review, so the review prompt owes
// nothing on the reopen, and the task ends once on version 2.
func TestAReopenedReviewTaskThatPublishesASecondVersionEndsOnceOnIt(t *testing.T) {
	eachReopen(t, func(h *harness, flow domain.Flow, reopen func(*harness, domain.TaskID) int64) {
		id := h.reviewDone(flow)
		turn := reopen(h, id)
		wantNoReview(h, id)
		pub := h.publish(id, "d2")
		fx := append(append([]task.Effect{}, pub.Effects...), h.turnEnded(id, turn).Effects...)
		want, deliveries := domain.Done, 0
		if flow == domain.Answering {
			want, deliveries = domain.Delivering, 1
			wantEffect(h.t, pub, task.Deliver, 2)
		}
		if got := h.get(id).State; got != want || len(fx) != deliveries {
			h.t.Fatalf("state %s with effects %+v, want %s with %d delivery", got, fx, want, deliveries)
		}
	})
}

// A first version that stood because the session ended, before any review prompt went in, is no wait for a review
// once a message reopens the task.
func TestAReopenedTaskWhoseSessionEndedBeforeItsReviewOwesNoReview(t *testing.T) {
	for name, reopen := range reopens {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			id := h.start(domain.Plain, "check it")
			h.running(id)
			h.publish(id, "d1")
			h.ok(h.report(id, task.Report{Kind: task.HarnessExited}))
			turn := reopen(h, id)
			wantNoReview(h, id)
			wantAnswered(h, id, h.turnEnded(id, turn))
		})
	}
}
