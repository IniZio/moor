package domain

import "testing"

func TestAProposalOfATaskIsToldToNoServiceItsTextNames(t *testing.T) {
	t.Parallel()
	nightly := ServicePerson("nightly")
	ask := Ask{Kind: AskPropose, Task: "7", From: nightly, Text: "Open the files host, @Ken and @nightly?"}
	got := audience(nil, nil, "Ken", nightly).AskTo(askTask("pr-evidence", "Ana"), ask)
	if line := reachLine(got); line != "Ana:started it Ken:named in it" {
		t.Fatalf("to = %q, want Ken, who decides, and the starter, and no service", line)
	}
}

func TestAProposalWithNoTaskThatNamesOnlyAServiceGoesToThoseWhoSavedItsSavedTask(t *testing.T) {
	t.Parallel()
	nightly := ServicePerson("nightly")
	change := &SpecChange{File: "tasks/pr-evidence.yaml", Base: 1, Text: "x"}
	task := Task{Spec: &Spec{Name: "pr-evidence", File: change.File}}
	savers := func(string) []Person { return []Person{"Ken", nightly} }
	silent, naming := audience(nil, nil), audience(nil, nil, nightly)
	silent.Savers, naming.Savers = savers, savers
	want := silent.AskTo(task, Ask{Kind: AskPropose, From: nightly, Text: "Say it plainly", Spec: change})
	got := naming.AskTo(task, Ask{Kind: AskPropose, From: nightly, Text: "Say it plainly, @nightly", Spec: change})
	if reachLine(want) != "Ken:saved pr-evidence" || !want.Nobody {
		t.Fatalf("to when it names nobody = %q nobody=%v, want Ken, who saved it, alone", reachLine(want), want.Nobody)
	}
	if reachLine(got) != reachLine(want) || got.Nobody != want.Nobody {
		t.Errorf("to when it names a service = %q nobody=%v, want %q nobody=%v", reachLine(got), got.Nobody, reachLine(want), want.Nobody)
	}
}

func TestAQuestionIsStillToldToAServiceItsTextNames(t *testing.T) {
	t.Parallel()
	nightly := ServicePerson("nightly")
	got := audience(nil, nil, nightly).AskTo(askTask("", "Mia"), Ask{Kind: AskQuestion, Text: "Is it ready, @nightly?"})
	if line := reachLine(got); line != "Mia:started it service:nightly:named in it" {
		t.Fatalf("to = %q, want the named service and the starter", line)
	}
}
