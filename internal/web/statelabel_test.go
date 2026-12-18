package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Every stopped task says Stopped in the head and the Inbox. A person's Stop says so on its part alone; a newer run and
// a revoked machine add a last Activity line, and the thread's end line says the cause.
func TestAStoppedTaskSaysStoppedAndItsCause(t *testing.T) {
	for _, c := range []struct {
		state       domain.State
		reason      string
		last, line  string
		replacedRev domain.Revision
	}{
		{domain.Cancelled, domain.ReasonStopped, "Agent stopped after 29s", "Stopped after 1m 00s.", ""},
		{domain.Superseded, "newer rev abc", "Stopped: replaced by a newer run", "Stopped after 1m 00s.", "abc"},
		{domain.Cancelled, domain.ReasonMachineRevoked, "Stopped: machine revoked", "Stopped before it started. Its machine was revoked.", ""},
	} {
		rows := (&script{id: "5"}).setUp().state(min2(1, 0), domain.Running, c.state, c.reason).rows
		task := taskIn("5", c.state)
		task.EndedAt = start.Add(min2(1, 0))
		v := buildRun(task, rows, start.Add(time.Hour))
		ledger := v.ledgerRows()
		if got := ledger[len(ledger)-1].Step.Name; v.Facts.State != "Stopped" || got != c.last {
			t.Errorf("%s: the head says %q and the last Activity line %q, want Stopped and %q", c.reason, v.Facts.State, got, c.last)
		}
		if got := v.statusLine(); got != c.line || v.replacedRev != c.replacedRev {
			t.Errorf("%s: the thread ends %q, replaced at %q, want %q at %q", c.reason, got, v.replacedRev, c.line, c.replacedRev)
		}
		if got := fieldsOf(task)[0].Value; got != "Stopped" {
			t.Errorf("%s: the Inbox says %q, want Stopped", c.reason, got)
		}
	}
}
