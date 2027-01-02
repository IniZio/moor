package web

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Every stopped task says Stopped in the head and the Inbox, and Activity has one stop line: the agent's own once it
// started, which names a newer task that replaced it, or a line of its own for a revoked machine.
func TestAStoppedTaskSaysStoppedAndItsCause(t *testing.T) {
	for _, c := range []struct {
		state       domain.State
		reason      string
		replacedBy  string
		last, line  string
		replacedRev domain.Revision
	}{
		{domain.Cancelled, domain.ReasonStopped, "", "Agent stopped after 29s", "Stopped after 1m 00s.", ""},
		{domain.Superseded, "newer rev abc", "12", "Agent stopped after 29s: replaced by", "Stopped after 1m 00s.", "abc"},
		{domain.Superseded, "newer rev abc", "", "Agent stopped after 29s: replaced by a newer task", "Stopped after 1m 00s.", "abc"},
		{domain.Cancelled, domain.ReasonMachineRevoked, "", "Stopped: host revoked", "Stopped before it started. Its host was revoked.", ""},
		{domain.Cancelled, domain.ReasonBoxImageChanged, "", "Stopped: Box image changed", "Stopped. The Box image changed, so a new Prepare follows.", ""},
	} {
		task, v := stoppedRun(c.state, c.reason, c.replacedBy)
		ledger := v.ledgerRows()
		last := ledger[len(ledger)-1].Step
		if inbox := fieldsOf(task)[0].Value; v.Facts.State != "Stopped" || inbox != "Stopped" || last.Name != c.last || last.Task != c.replacedBy {
			t.Errorf("%s: the head says %q, the Inbox %q and the last Activity line %q #%s, want Stopped and %q #%s", c.reason, v.Facts.State, inbox,
				last.Name, last.Task, c.last, c.replacedBy)
		}
		if stops := stopLineCount(ledger); stops != 1 {
			t.Errorf("%s: Activity has %d stop lines", c.reason, stops)
		}
		if got := v.statusLine(); got != c.line || v.replacedRev != c.replacedRev {
			t.Errorf("%s: the thread ends %q, replaced at %q, want %q at %q", c.reason, got, v.replacedRev, c.line, c.replacedRev)
		}
	}
}

// stoppedRun is task 5 stopped a minute in for reason: before a host took it, else after its agent started.
func stoppedRun(state domain.State, reason, replacedBy string) (domain.Task, runView) {
	rows := (&script{id: "5"}).setUp().state(min2(1, 0), domain.Running, state, reason).rows
	if reason == domain.ReasonMachineRevoked || reason == domain.ReasonBoxImageChanged {
		rows = (&script{id: "5"}).state(0, 0, domain.Queued, "started").state(min2(1, 0), domain.Queued, state, reason).rows
	}
	task := taskIn("5", state)
	task.EndedAt = start.Add(min2(1, 0))
	v := buildRun(task, rows, start.Add(time.Hour))
	v.ReplacedBy = replacedBy
	return task, v
}

func stopLineCount(ledger []ledgerRow) int {
	n := 0
	for _, r := range ledger {
		if strings.HasPrefix(r.Step.Name, "Stopped") || strings.HasPrefix(r.Step.Name, "Agent stopped") {
			n++
		}
	}
	return n
}

// A task replaced while queued has no agent line, so its one stop line names the newer task.
func TestATaskReplacedBeforeItsAgentStartedSaysSoOnALineOfItsOwn(t *testing.T) {
	rows := (&script{id: "5"}).state(0, 0, domain.Queued, "started").state(min2(1, 0), domain.Queued, domain.Superseded, "newer rev abc").rows
	task := taskIn("5", domain.Superseded)
	task.EndedAt = start.Add(min2(1, 0))
	v := buildRun(task, rows, start.Add(time.Hour))
	v.ReplacedBy = "12"
	ledger := v.ledgerRows()
	if last := ledger[len(ledger)-1].Step; last.Name != "Stopped: replaced by" || last.Task != "12" {
		t.Errorf("the last Activity line is %q #%s", last.Name, last.Task)
	}
}

func TestTheThreadNamesTheNewerTaskThatReplacedATask(t *testing.T) {
	for id, want := range map[string]string{
		"12": `A newer task, <a id="replaced-by" class="` + lnkClass + `" href="/tasks/12">#12</a>, replaced it.`,
		"":   "A newer task replaced it.",
	} {
		var b bytes.Buffer
		if err := replacedLine(runView{Stop: stopReplaced, ReplacedBy: id}).Render(context.Background(), &b); err != nil || b.String() != want {
			t.Errorf("%q: %q %v, want %q", id, b.String(), err, want)
		}
	}
}
