package domain

import (
	"testing"
	"time"
)

func TestAProposalWithNoTaskStaysWithItsSaverWhicheverRepositoryItsSavedTaskRunsOn(t *testing.T) {
	ask := Ask{ID: 169, Kind: AskPropose, From: ServicePerson("nightly"), Text: "Say it plainly", Created: inboxAt, Spec: &SpecChange{File: "tasks/regression-check.yaml", Base: 23, Text: "x"}}
	aud := audience(nil, []Person{"Lee"})
	aud.Savers = func(string) []Person { return []Person{"Ken"} }
	in := InboxInput{Me: "Ken", Aud: aud, Asks: []Ask{ask}, Now: inboxAt, Since: inboxAt.Add(-time.Hour)}
	if got := InboxOf(in).Waiting; len(got) != 1 || got[0].Why != "You saved regression-check" {
		t.Fatalf("waiting for the saver = %+v", got)
	}
	in.Me = "Lee"
	if got := InboxOf(in).Waiting; len(got) != 0 {
		t.Fatalf("waiting for one who only pushes to a repository = %+v", got)
	}
}
