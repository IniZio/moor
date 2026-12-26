package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAFailedReplyLeavesOneNoteAndTheTaskGoesOn(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	before, n := h.get(id), len(h.mem.Events(id))
	const why = "The reply to kai on GitHub was not posted: GitHub answered 502"
	h.ok(h.svc.ReplyFailed(h.ctx(), id, "github-comment-7", why))
	rows := h.mem.Events(id)
	if len(rows) != n+1 || rows[n].Kind != domain.KindNote {
		t.Fatalf("%d rows, want one note more than %d", len(rows), n)
	}
	var d domain.NoteData
	if err := json.Unmarshal(rows[n].Data, &d); err != nil {
		t.Fatal(err)
	}
	phase, detail := domain.NotePhase(d.Text)
	if line, said := domain.ReadReplyFailed(detail); phase != domain.PhaseReplyFailed || line != "github-comment-7" || said != why {
		t.Errorf("note %q, want the reply's failure for github-comment-7 and why", d.Text)
	}
	if got := h.get(id); got.State != domain.Running || got.Deadline != before.Deadline {
		t.Errorf("task moved from %+v to %+v", before, got)
	}
}
