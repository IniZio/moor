package domain

import (
	"testing"
	"time"
)

func TestAProposalWithNoTaskReachesTheWatchersOfItsSavedTaskThenThePeopleWhoPushToTheRepositoryOfItsNewestTask(t *testing.T) {
	ask := Ask{ID: 1, Kind: AskPropose, From: ServicePerson("nightly"), Text: "Say it plainly", Created: inboxAt, Spec: &SpecChange{File: "tasks/pr-evidence.yaml", Base: 1, Text: "x"}}
	repo := Repo{Host: "github.com", Path: "example-org/shop-web"}
	saved := map[string]Repo{ask.Spec.File: repo}
	watching := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true}}, nil)
	got := InboxOf(InboxInput{Me: "Mia", Aud: watching, Asks: []Ask{ask}, Saved: saved, Since: inboxAt.Add(-time.Hour)}).Waiting
	if len(got) != 1 || got[0].Kind != InboxProposal || got[0].Why != "You watch pr-evidence" || got[0].Task.ID != "" || got[0].Task.Repo != repo {
		t.Fatalf("waiting for a watcher = %+v", got)
	}
	if got := InboxOf(InboxInput{Me: "Ken", Aud: watching, Asks: []Ask{ask}, Saved: saved}).Waiting; len(got) != 0 {
		t.Fatalf("waiting for one who does not watch = %+v", got)
	}
	pushers := audience(nil, nil)
	pushers.Push = func(r Repo) []Person {
		if r == repo {
			return []Person{"Ken"}
		}
		return nil
	}
	got = InboxOf(InboxInput{Me: "Ken", Aud: pushers, Asks: []Ask{ask}, Saved: saved}).Waiting
	if len(got) != 1 || got[0].Why != "You can push to shop-web" {
		t.Fatalf("waiting for one who pushes = %+v", got)
	}
}
