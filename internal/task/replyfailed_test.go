package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAFailedReplyLeavesOneErrorRowAndTheTaskGoesOn(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	before, n := h.get(id), len(h.mem.Events(id))
	h.ok(h.svc.ReplyFailed(h.ctx(), id, "The reply to kai on GitHub was not posted: GitHub answered 502"))
	rows := h.mem.Events(id)
	if len(rows) != n+1 || rows[n].Kind != domain.KindError {
		t.Fatalf("%d rows, want one error row more than %d", len(rows), n)
	}
	var d domain.ErrorData
	if err := json.Unmarshal(rows[n].Data, &d); err != nil || d.Text != "The reply to kai on GitHub was not posted: GitHub answered 502" {
		t.Errorf("row %q, %v", d.Text, err)
	}
	if got := h.get(id); got.State != domain.Running || got.Deadline != before.Deadline {
		t.Errorf("task moved from %+v to %+v", before, got)
	}
}
