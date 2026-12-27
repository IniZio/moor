package task_test

import (
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// reviewed is a running task whose first version waits for its review: its first turn ended, the review prompt went in
// and the agent started a turn on it, as the rows of a saved task with a review step read.
func (h *harness) reviewed(flow domain.Flow) domain.TaskID {
	h.t.Helper()
	id := h.prompted(flow)
	h.ok(h.report(id, task.Report{Kind: task.Working}))
	return id
}

// prompted is a running task whose first turn published its first version and ended, and whose review prompt went in.
func (h *harness) prompted(flow domain.Flow) domain.TaskID {
	h.t.Helper()
	id := h.start(flow, "check it")
	h.running(id)
	h.publish(id, "d1")
	h.turnEnded(id, 1)
	wantEffect(h.t, h.ok(h.svc.ReviewTurn(h.ctx(), id)), task.SendReviewTurn, 1)
	if got := h.get(id).State; got != domain.Running {
		h.t.Fatalf("state %s before the review turn ended, want running", got)
	}
	return id
}

func TestReplicasHearingTheReviewTurnEndTogetherMoveTheTaskOnce(t *testing.T) {
	mem := tasktest.NewMemory()
	h := newHarnessOn(t, mem, nil)
	id := h.reviewed(domain.Answering)
	run := h.get(id).Run
	replicas := []*task.Service{task.New(mem, h.clock, cfg), task.New(mem, h.clock, cfg), task.New(mem, h.clock, cfg)}
	heard := make(chan task.Outcome, 24)
	var wg sync.WaitGroup
	for range 8 {
		for _, svc := range replicas {
			wg.Go(func() {
				out, err := svc.Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: run, Turn: 2})
				if err != nil {
					t.Error(err)
				}
				heard <- out
			})
		}
	}
	wg.Wait()
	close(heard)
	deliveries := 0
	for out := range heard {
		deliveries += len(out.Effects)
	}
	got := states(h, id)
	if deliveries != 1 || h.get(id).State != domain.Delivering || got[len(got)-1] != "running>delivering" || countState(got, "running>delivering") != 1 {
		t.Fatalf("%d deliveries owed, state %s, state rows %v", deliveries, h.get(id).State, got)
	}
}

func countState(rows []string, want string) int {
	n := 0
	for _, r := range rows {
		if r == want {
			n++
		}
	}
	return n
}
