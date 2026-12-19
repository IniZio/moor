package domain

import (
	"testing"
	"time"
)

func TestATerminalPromptOfATaskAnEventStartedReachesEveryWatcherOfItsRepositoryOrSavedTask(t *testing.T) {
	repo := Repo{Host: "github.com", Path: "example-org/shop-web"}
	event := Task{ID: "1", Repo: repo, StartedBy: EventPerson("github"), Spec: &Spec{Name: "dependency-check"}, State: Running}
	person := Task{ID: "2", Repo: repo, StartedBy: "Mia", State: Running}
	watches := map[Person]Watches{"Lee": {RepoScope(repo): true}, "Zed": {SpecScope("dependency-check"): true}}
	in := InboxInput{Tasks: []Task{event, person}, Prompts: map[TaskID]time.Time{"1": inboxAt, "2": inboxAt}, Aud: audience(watches, nil), Since: inboxAt.Add(-time.Hour)}
	for me, want := range map[Person]string{"Lee": "You watch example-org/shop-web", "Zed": "You watch dependency-check"} {
		in.Me = me
		got := InboxOf(in).Waiting
		if len(got) != 1 || got[0].Kind != InboxPrompt || got[0].Task.ID != "1" || got[0].Why != want || got[0].Watch == (Watch{}) {
			t.Errorf("%s's Inbox holds %+v, want the prompt of task 1 because %q", me, got, want)
		}
	}
	in.Me = "Ana"
	if got := InboxOf(in).Waiting; len(got) != 0 {
		t.Errorf("a person who watches nothing holds %+v", got)
	}
}
