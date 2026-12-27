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

func TestAReviewTurnThatEndsWithNoNewVersionAcceptsTheFirst(t *testing.T) {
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
		for name, turn := range map[string]int64{"next number": 2, "old number": 1} {
			t.Run(c.flow.String()+" "+name, func(t *testing.T) { reviewTurnEnds(t, c.flow, turn, c.state, c.fx) })
		}
	}
}

// reviewTurnEnds ends the review turn as number turn: Claude Code's turn that left shells running ends with the number
// of the turn before it.
func reviewTurnEnds(t *testing.T, flow domain.Flow, turn int64, want domain.State, fx int) {
	t.Helper()
	h := newHarness(t)
	id := h.reviewed(flow)
	out := h.turnEnded(id, turn)
	if got := h.get(id).State; got != want || len(out.Effects) != fx {
		t.Fatalf("state %s with effects %+v after the review turn ended, want %s", got, out.Effects, want)
	}
	if fx == 1 {
		wantEffect(t, out, task.Deliver, 1)
	}
	if r := lastState(h, id).Reason; r != domain.ReasonReviewedInSession {
		t.Errorf("reason %q, want %q", r, domain.ReasonReviewedInSession)
	}
}

func TestTheFirstTurnHeardAgainBeforeTheReviewTurnStartsLeavesTheTaskRunning(t *testing.T) {
	h := newHarness(t)
	id := h.prompted(domain.Plain)
	h.turnEnded(id, 1)
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("state %s, want running until the agent takes the review prompt", got)
	}
}

// An older portal noted the review turn's end and left the task running. The runner tells the session's last line
// again to the replica that opens its watch, as after a deploy, and that replica ends the task.
func TestAReviewEndAnOlderPortalNotedIsFinishedWhenTheTurnIsHeardAgain(t *testing.T) {
	mem := tasktest.NewMemory()
	h := newHarnessOn(t, mem, nil)
	id := h.reviewed(domain.Answering)
	h.ok(h.report(id, task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseTurn, "2")}))
	if got := h.get(id).State; got != domain.Running {
		t.Fatalf("state %s, want the stuck running task an older portal left", got)
	}
	started := task.New(mem, h.clock, cfg)
	out := h.ok(started.Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: h.get(id).Run, Turn: 2}))
	if got := h.get(id).State; got != domain.Delivering {
		t.Fatalf("state %s after the turn was heard again, want delivering", got)
	}
	wantEffect(t, out, task.Deliver, 1)
	if again := h.ok(started.Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: h.get(id).Run, Turn: 2})); len(again.Events) != 0 || len(again.Effects) != 0 {
		t.Fatalf("a third hearing wrote %v with effects %+v", kinds(again.Events), again.Effects)
	}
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
