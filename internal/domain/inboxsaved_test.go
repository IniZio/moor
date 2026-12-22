package domain

import (
	"testing"
	"time"
)

func TestAProposalWithNoTaskReachesTheWatchersOfItsSavedTaskThenThePeopleWhoSavedIt(t *testing.T) {
	ask := Ask{ID: 1, Kind: AskPropose, From: ServicePerson("nightly"), Text: "Say it plainly", Created: inboxAt, Spec: &SpecChange{File: "tasks/pr-evidence.yaml", Base: 1, Text: "x"}}
	savers := func(string) []Person { return []Person{"Ken", ServicePerson("nightly"), "agent", "Ken"} }
	watching := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true}}, []Person{"Ana"})
	watching.Savers = savers
	got := InboxOf(InboxInput{Me: "Mia", Aud: watching, Asks: []Ask{ask}, Since: inboxAt.Add(-time.Hour)}).Waiting
	if len(got) != 1 || got[0].Kind != InboxProposal || got[0].Why != "You watch pr-evidence" || got[0].Task.ID != "" || got[0].Task.Repo != (Repo{}) {
		t.Fatalf("waiting for a watcher = %+v", got)
	}
	if got := InboxOf(InboxInput{Me: "Ken", Aud: watching, Asks: []Ask{ask}}).Waiting; len(got) != 0 {
		t.Fatalf("waiting for a saver while someone watches = %+v", got)
	}
	nobody := audience(nil, []Person{"Ana"})
	nobody.Savers = savers
	got = InboxOf(InboxInput{Me: "Ken", Aud: nobody, Asks: []Ask{ask}}).Waiting
	if len(got) != 1 || got[0].Why != "You saved pr-evidence" {
		t.Fatalf("waiting for a saver when nobody watches = %+v", got)
	}
	for _, p := range []Person{"Ana", ServicePerson("nightly"), "agent"} {
		if got := InboxOf(InboxInput{Me: p, Aud: nobody, Asks: []Ask{ask}}).Waiting; len(got) != 0 {
			t.Errorf("waiting for %s, who did not save it as a person = %+v", p, got)
		}
	}
	if d := nobody.AskTo(Task{Spec: &Spec{Name: "pr-evidence", File: ask.Spec.File}}, ask); !d.Nobody || len(d.To) != 1 || d.To[0].Person != "Ken" {
		t.Errorf("reach when nobody watches = %+v, want Ken alone and nobody watching", d)
	}
}
