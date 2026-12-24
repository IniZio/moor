package domain

import "testing"

func TestAProposalWithNoTaskReachesWhoWatchesItsSavedTaskByTheNameItsTasksCarry(t *testing.T) {
	t.Parallel()
	aud := audience(map[Person]Watches{"Mia": {SpecScope("Licence audit"): true}, "Ken": {SpecScope("PR evidence"): true}}, nil)
	names := map[string]SpecName{"tasks/licence-audit.yaml": "Licence audit", "tasks/pr-evidence.yaml": "PR evidence"}
	aud.SpecNameOf = func(file string) SpecName { return names[file] }
	ask := Ask{ID: 1, Kind: AskPropose, From: ServicePerson("nightly"), Text: "Say it plainly", Created: inboxAt, Spec: &SpecChange{File: "tasks/licence-audit.yaml", Base: 1, Text: "x"}}
	if got := reachLine(aud.TasklessTo(ask)); got != "Mia:watching this saved task" {
		t.Errorf("the proposal reaches %q, want Mia, who watches Licence audit", got)
	}
	got := InboxOf(InboxInput{Me: "Mia", Aud: aud, Asks: []Ask{ask}}).Waiting
	if len(got) != 1 || got[0].Why != "You watch Licence audit" {
		t.Errorf("waiting for the watcher = %+v", got)
	}
	if got := InboxOf(InboxInput{Me: "Ken", Aud: aud, Asks: []Ask{ask}}).Waiting; len(got) != 0 {
		t.Errorf("waiting for a watcher of another saved task = %+v", got)
	}
}
