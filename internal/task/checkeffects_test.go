package task_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestSupersedingATaskReportsItAndItsMoveNamesTheNewerRev(t *testing.T) {
	h := newHarness(t)
	old := h.reach(domain.Answering, domain.Running)
	out := newerRevOf(h, old, "rev-2")
	if !slices.ContainsFunc(out.Effects, func(e task.Effect) bool { return e.Kind == task.Superseded && e.Task == old }) {
		t.Errorf("effects %+v, want one that supersedes %s", out.Effects, old)
	}
	row, _, err := h.mem.NewestState(h.ctx(), old)
	if err != nil {
		t.Fatal(err)
	}
	var d domain.StateData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		t.Fatal(err)
	}
	if by, ok := task.SupersededBy(d.Reason); !ok || by != "rev-2" {
		t.Errorf("superseded by %q from %q", by, d.Reason)
	}
}

func TestAFailedCheckIsNotedOnTheTaskOnceWhateverTheReason(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	for _, reason := range []string{"create the check: 403", "list the checks: 403"} {
		if _, err := h.svc.CheckFailed(h.ctx(), id, reason); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, row := range h.mem.Events(id) {
		var d domain.NoteData
		if row.Kind != domain.KindNote || json.Unmarshal(row.Data, &d) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(d.Text); phase == domain.PhaseCheckFailed {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d notes, want 1", n)
	}
}
