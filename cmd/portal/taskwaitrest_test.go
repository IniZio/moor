package main

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// restRig is thread task 31 at rest since its agent's first turn ended, and mia's agent, whose waits are short.
type restRig struct {
	*tryRig
	clock *tasktest.Clock
	svc   *task.Service
	say   func(string, map[string]any) (string, bool)
}

func newRestRig(t *testing.T) *restRig {
	t.Helper()
	r := newTryRigWith(t, "", func(c *config) { c.boxWait, c.streamPoll = 300*time.Millisecond, 20*time.Millisecond })
	in := seeded("31", 0, domain.Running, "Mia")
	in.InThread, in.Runner, in.Run = true, "r1", 1
	r.app.seed(in)
	clock := tasktest.NewClock(time.Now())
	rr := &restRig{tryRig: r, clock: clock, svc: task.New(r.app.store(), clock, task.Config{TimeLimit: 48 * time.Hour}), say: r.agentOf(r.as(homeWriter).session())}
	rr.did(rr.svc.Report(context.Background(), "31", task.Report{Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}))
	return rr
}

func (r *restRig) did(_ task.Outcome, err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *restRig) park() {
	r.t.Helper()
	before := r.lastRow()
	r.clock.Advance(domain.ParkAfter)
	r.did(r.svc.TimeLimit(context.Background(), "31"))
	if text, _ := r.say("task_read", map[string]any{"task": "31", "after": json.Number(before)}); !strings.Contains(text, domain.PhaseParked) {
		r.t.Fatalf("no row says the slot was given up: %q", text)
	}
}

var lastRowLine = regexp.MustCompile(`\nlast row: (\d+)\n$`)

func (r *restRig) lastRow() string {
	r.t.Helper()
	text, _ := r.say("task_read", map[string]any{"task": "31"})
	m := lastRowLine.FindStringSubmatch(text)
	if m == nil {
		r.t.Fatalf("task_read prints no last row: %q", text)
	}
	return m[1]
}

func (r *restRig) waits(step, after string, holds bool) {
	r.t.Helper()
	text, isErr := r.say("task_wait", map[string]any{"task": "31", "after": json.Number(after)})
	if isErr || strings.HasPrefix(text, "task 31 is still working: ") != holds {
		r.t.Errorf("%s, after=%s: error %v, held %v, want %v: %q", step, after, isErr, !holds, holds, text)
	}
}

func TestAWaitFromTheLastRowOfATaskAtRestHolds(t *testing.T) {
	t.Parallel()
	r := newRestRig(t)
	r.waits("no row named", "0", false)
	r.waits("nothing came since", r.lastRow(), true)
}

func TestAWaitOnATaskAtRestHoldsWhenItOnlyGivesUpItsSlot(t *testing.T) {
	t.Parallel()
	r := newRestRig(t)
	seen := r.lastRow()
	r.park()
	r.waits("the slot given up", seen, true)
}

func TestAWaitOnATaskAtRestEndsOnItsNextTurnEndQuestionOrEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newRestRig(t)
	r.park()
	seen := r.lastRow()
	r.did(r.svc.Report(ctx, "31", task.Report{Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 2}))
	r.waits("a turn ended", seen, false)
	seen = r.lastRow()
	r.did(r.svc.RecordAsk(ctx, "31", domain.AskData{Ask: 1, Kind: domain.AskQuestion, Event: domain.AskCreated, Text: "Which one?"}))
	r.waits("a question", seen, false)
	seen = r.lastRow()
	r.did(r.svc.End(ctx, "31"))
	r.waits("the end", seen, false)
}
