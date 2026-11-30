package task_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestBoxMovedWritesABoxRowThatTheFoldReads(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	var rows []domain.EventRow
	for _, r := range []task.Report{
		{Kind: task.BoxMoved, Box: domain.BoxStarting},
		{Kind: task.BoxMoved, Box: domain.BoxFailed, Text: "image pull failed"},
	} {
		out := h.ok(h.report(id, r))
		if k := kinds(out.Events); len(k) != 1 || k[0] != domain.KindBox {
			t.Fatalf("%v wrote %v", r.Box, k)
		}
		rows = append(rows, out.Events...)
	}
	var data domain.BoxData
	if err := json.Unmarshal(rows[1].Data, &data); err != nil || data.State != domain.BoxFailed || data.Detail != "image pull failed" {
		t.Fatalf("row = %s, %v", rows[1].Data, err)
	}
	if got, ok := domain.BoxStateOf(rows); !ok || got != domain.BoxFailed {
		t.Errorf("the rows fold to %q, %v", got, ok)
	}
	if got := h.get(id); got.State != domain.Running || got.Gen != 0 {
		t.Errorf("a Box moving changed the task: %+v", got)
	}
}

func TestBoxMovedNeedsAKnownStateAndATaskThatLivesOrIsKept(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	for _, box := range []domain.BoxState{"", "hibernating"} {
		if _, err := h.report(id, task.Report{Kind: task.BoxMoved, Box: box}); !errors.Is(err, task.ErrBadInput) {
			t.Errorf("state %q: err = %v", box, err)
		}
	}
	if _, err := h.report(h.reach(domain.Plain, domain.Cancelled), task.Report{Kind: task.BoxMoved, Box: domain.BoxStopped}); !refused(err) {
		t.Errorf("a cancelled task: err = %v", err)
	}
	kept := h.reach(domain.Plain, domain.Done)
	if out := h.ok(h.report(kept, task.Report{Kind: task.BoxMoved, Box: domain.BoxStopped})); len(out.Events) != 1 {
		t.Errorf("a done task's Box stopping wrote %v", kinds(out.Events))
	}
}

func TestBoxMovedFromAnOlderRunIsStale(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	_, err := h.svc.Report(h.ctx(), id, task.Report{Kind: task.BoxMoved, Box: domain.BoxReady, Run: h.get(id).Run + 1, Runner: "r1"})
	if !errors.Is(err, task.ErrStaleReport) {
		t.Fatalf("err = %v", err)
	}
}
