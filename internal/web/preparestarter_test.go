package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The Inbox ledger and the prompt step of a Prepare say the act that started it, not a prompt a person typed.
func TestAPreparesLedgerAndPromptStepSayTheActThatStartedIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		by     domain.Person
		asked  domain.TaskID
		ledger string
	}{
		{"an Apply in a thread", "Mia", "12", "Started by Mia, Apply in task #12."},
		{"Prepare now", "Mia", "", "Started by Mia, Prepare now."},
		{"moor on its own", domain.EventPerson(domain.SetupSource), "", "Started by moor, no ready state for the setup line."},
	}
	for _, c := range cases {
		task := taskIn("145", domain.Running)
		task.StartedBy, task.Prepare = c.by, &domain.Prepare{Machine: "build-1", Key: "k", Setup: "make setup", Asked: c.asked}
		rows := (&script{id: "145"}).setUp().rows
		if got := ledgerOf(task, rows, personNames{}, start.Add(min2(3, 0)))[0].Text; got != c.ledger {
			t.Errorf("%s: the ledger starts %q, want %q", c.name, got, c.ledger)
		}
		if log := partOf(t, buildRun(task, rows, start.Add(min2(3, 0))), "setup").Steps[3].Log; log[0] != "from moor's Prepare prompt" {
			t.Errorf("%s: the prompt step says %q, want it from moor's Prepare prompt", c.name, log[0])
		}
	}
}
