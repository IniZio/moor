package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A task a person stopped says Stopped in the head and on its part; one a revoked machine cancelled keeps Cancelled.
func TestAStoppedTaskSaysStoppedAndOneCancelledForAnotherReasonSaysCancelled(t *testing.T) {
	for _, c := range []struct{ reason, state, head string }{
		{domain.ReasonStopped, "Stopped", "stopped after 29s"},
		{"machine revoked", "Cancelled", "cancelled after 29s"},
	} {
		rows := (&script{id: "5"}).setUp().state(min2(1, 0), domain.Running, domain.Cancelled, c.reason).rows
		task := taskIn("5", domain.Cancelled)
		task.EndedAt = start.Add(min2(1, 0))
		v := buildRun(task, rows, start.Add(time.Hour))
		if v.Facts.State != c.state || v.partOf(partAgent).Head != c.head {
			t.Errorf("%s: the head says %q and the part %q, want %q and %q", c.reason, v.Facts.State, v.partOf(partAgent).Head, c.state, c.head)
		}
		tl := readTimeline(task, rows)
		if got := fieldsOf(task, tl)[0].Value; got != c.state {
			t.Errorf("%s: the Inbox says %q, want %q", c.reason, got, c.state)
		}
	}
}
