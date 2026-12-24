package domain

import "testing"

func TestAProposalWithNoTaskReachesWhoWatchesOrSavedItsSavedTaskAndASettingsOneWhoSavedThem(t *testing.T) {
	t.Parallel()
	nightly := ServicePerson("nightly")
	aud := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true}}, nil, nightly)
	aud.Savers = func(string) []Person { return []Person{"Ken", nightly} }
	saved := Ask{Kind: AskPropose, From: nightly, Text: "Say it plainly, @nightly", Spec: &SpecChange{File: "tasks/pr-evidence.yaml", Base: 1, Text: "x"}}
	if got := reachLine(aud.TasklessTo(saved)); got != "Mia:watching this saved task" {
		t.Errorf("a saved task's proposal reaches %q, want its watcher, and no service", got)
	}
	settings := Ask{Kind: AskPropose, From: nightly, Text: "Say it plainly, @nightly", Spec: &SpecChange{File: SettingsDoc, Base: 1, Text: "x"}}
	if got := reachLine(aud.TasklessTo(settings)); got != "Ken:saved the organisation settings" {
		t.Errorf("a settings proposal reaches %q, want who saved them and no watcher of a saved task", got)
	}
	aud.Savers = func(string) []Person { return []Person{nightly, "agent"} }
	if got := aud.TasklessTo(settings); len(got.To) != 0 {
		t.Errorf("a settings proposal that only a service and the agent saved reaches %v, want nobody", got.To)
	}
}
