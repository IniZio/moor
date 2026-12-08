package task_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type failure struct {
	task domain.Task
	from domain.State
}

func (h *harness) watchFailures() *[]failure {
	var seen []failure
	h.svc.NotifyMoved(func(_ context.Context, t domain.Task, from domain.State) {
		if t.State == domain.Failed || t.State == domain.Unanswered {
			seen = append(seen, failure{t, from})
		}
	})
	return &seen
}

func TestAFailedTaskIsToldOnceWithTheStateItFailedFrom(t *testing.T) {
	h := newHarness(t)
	seen := h.watchFailures()
	early := h.start(domain.Answering, "")
	h.slot(early)
	h.ok(h.report(early, task.Report{Kind: task.PartFailed, Text: "no box"}))
	late := h.start(domain.Answering, "")
	h.running(late)
	h.ok(h.report(late, task.Report{Kind: task.PartLost, Text: "the box container is gone"}))
	h.ok(h.report(late, task.Report{Kind: task.PartLost, Text: "the box container is gone"}))
	if len(*seen) != 2 || (*seen)[0].task.ID != early || (*seen)[0].from != domain.Starting || (*seen)[0].task.Failure != "no box" ||
		(*seen)[1].task.ID != late || (*seen)[1].from != domain.Running || (*seen)[1].task.State != domain.Failed {
		t.Fatalf("told %+v", *seen)
	}
}

func TestATaskWhoseAskExpiredUnansweredIsToldOnce(t *testing.T) {
	h := newHarness(t)
	seen := h.watchFailures()
	id := h.reach(domain.Answering, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.advance(cfg.AskExpiry)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	_, _ = h.svc.TimeLimit(h.ctx(), id)
	if len(*seen) != 1 || (*seen)[0].task.State != domain.Unanswered || (*seen)[0].from != domain.Waiting {
		t.Fatalf("told %+v", *seen)
	}
}

func TestATaskThatDoesNotFailTellsNothing(t *testing.T) {
	h := newHarness(t)
	seen := h.watchFailures()
	h.reach(domain.Answering, domain.Done)
	h.reach(domain.Answering, domain.Cancelled)
	h.reach(domain.Answering, domain.Superseded)
	if len(*seen) != 0 {
		t.Fatalf("told %+v", *seen)
	}
}
