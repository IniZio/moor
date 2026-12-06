package domain

import (
	"strings"
	"testing"
	"time"
)

func askTask(spec SpecName, by Person) Task {
	t := Task{ID: "7", Repo: Repo{Host: "github.com", Path: "example-org/shop-web"}, StartedBy: by, State: Waiting}
	if spec != "" {
		t.Spec = &Spec{Name: spec, File: "tasks/" + string(spec) + ".yaml"}
	}
	return t
}

func audience(levels map[Person]Levels, push []Person, named ...Person) Audience {
	return Audience{Levels: levels, Push: func(Repo) []Person { return push }, Named: func(Ask) []Person { return named }}
}

func reachLine(d AskReach) string {
	var parts []string
	for _, r := range d.To {
		parts = append(parts, string(r.Person)+":"+r.Why)
	}
	return strings.Join(parts, " ")
}

func TestAskToFollowsEachPersonsLevel(t *testing.T) {
	repo, spec := RepoScope(Repo{Host: "github.com", Path: "example-org/shop-web"}), SpecScope("pr-evidence")
	tests := []struct {
		name   string
		task   Task
		aud    Audience
		want   string
		nobody bool
	}{
		{"the starter is reached by default", askTask("", "Mia"), audience(nil, nil), "Mia:started it", false},
		{"an event starter is nobody", askTask("", "event:github"), audience(nil, nil), "", false},
		{"a spec level of all watches the spec", askTask("pr-evidence", "Ana"), audience(map[Person]Levels{"Ken": {spec: WatchAll}}, nil), "Ana:started it Ken:watching this saved task", false},
		{"a repository level of all watches the repository", askTask("", "Ana"), audience(map[Person]Levels{"Ken": {repo: WatchAll}}, nil), "Ana:started it Ken:watching shop-web", false},
		{"the spec level beats the repository level", askTask("pr-evidence", "Ana"), audience(map[Person]Levels{"Ken": {repo: WatchAll, spec: Ignore}}, nil), "Ana:started it", false},
		{"ignore drops the starter", askTask("", "Ana"), audience(map[Person]Levels{"Ana": {repo: Ignore}}, nil), "", false},
		{"ignore never hides an ask that names the person", askTask("", "Ana"), audience(map[Person]Levels{"Ana": {repo: Ignore}}, nil, "Ana"), "Ana:named in it", false},
		{"a named person with no level is reached", askTask("", "Mia"), audience(nil, nil, "Ken"), "Ken:named in it Mia:started it", false},
		{
			"nobody covers a spec ask, so push goes to the pushers who do not ignore it", askTask("pr-evidence", "event:github"),
			audience(map[Person]Levels{"Ken": {spec: Ignore}}, []Person{"Ken", "Mia"}), "Mia:push on shop-web", true,
		},
		{"nobody covers a plain task, so it has no one", askTask("", "event:github"), audience(nil, []Person{"Mia"}), "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.aud.AskTo(tc.task, Ask{Text: "?"})
			line := reachLine(got)
			if line != tc.want || got.Nobody != tc.nobody {
				t.Fatalf("to = %q nobody=%v, want %q nobody=%v", line, got.Nobody, tc.want, tc.nobody)
			}
		})
	}
}

func TestForYouHoldsAsksToMeAndMyEndedTasksNewestFirst(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	mine, watched, other := askTask("", "Mia"), askTask("pr-evidence", "Ana"), askTask("", "Ana")
	mine.ID, watched.ID, other.ID = "1", "2", "3"
	ended := askTask("", "Mia")
	ended.ID, ended.State, ended.EndedAt = "4", Done, at.Add(-time.Hour)
	opened := ended
	opened.ID = "5"
	aud := audience(map[Person]Levels{"Mia": {SpecScope("pr-evidence"): WatchAll}}, nil)
	in := ForYouInput{
		Me: "Mia", Tasks: []Task{mine, watched, other, ended, opened}, Aud: aud,
		Asks: []Ask{
			{ID: 1, Task: "1", Kind: AskQuestion, Text: "Hello or howdy? Both fit.", Created: at},
			{ID: 2, Task: "2", Kind: AskQuestion, Text: "Bump CI?", Created: at.Add(time.Minute)},
			{ID: 3, Task: "3", Kind: AskQuestion, Text: "Not mine?", Created: at},
			{ID: 4, Task: "1", Kind: AskQuestion, Text: "Answered?", Created: at, Answered: true},
		},
		Seen: map[TaskID]time.Time{"5": at},
	}
	got := ForYou(in)
	var ids []TaskID
	for _, it := range got {
		ids = append(ids, it.Task.ID)
	}
	if len(ids) != 3 || ids[0] != "2" || ids[1] != "1" || ids[2] != "4" {
		t.Fatalf("for you = %v, want 2 1 4", ids)
	}
	if got[0].Personal || !got[1].Personal || !got[2].Personal || got[1].Why != "asks you: Hello or howdy?" {
		t.Fatalf("items = %+v", got)
	}
}

func TestThePullRequestAuthorSeesTheEndOfAnEventTask(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	task := askTask("pr-evidence", EventPerson("github"))
	task.State, task.EndedAt = Done, at
	aud := audience(nil, nil)
	aud.Author = func(Task) Person { return "github.com/42" }
	forYou := func(me Person) []ForYouItem {
		return ForYou(ForYouInput{Me: me, Tasks: []Task{task}, Aud: aud, Seen: map[TaskID]time.Time{}})
	}
	if got := forYou("github.com/42"); len(got) != 1 || !got[0].Personal {
		t.Fatalf("the author's for you = %+v, want the ended task", got)
	}
	if got := forYou("github.com/7"); len(got) != 0 {
		t.Fatalf("an unrelated person's for you = %+v, want none", got)
	}
	ask := Ask{ID: 1, Task: task.ID, Kind: AskQuestion, Text: "Ship it?", Created: at}
	if d := aud.AskTo(task, ask); reachLine(d) != "github.com/42:wrote its pull request" {
		t.Fatalf("ask reaches %q", reachLine(d))
	}
}

func TestAProposalStaysUntilTheTaskIsOpenedAfterIt(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	task := askTask("", "Mia")
	task.State = Done
	in := ForYouInput{
		Me: "Mia", Tasks: []Task{task}, Aud: audience(nil, nil), Seen: map[TaskID]time.Time{},
		Asks: []Ask{{ID: 1, Task: "7", Kind: AskPropose, Branch: "ask-7", Created: at}},
	}
	if got := ForYou(in); len(got) != 1 || got[0].Why != "home change for you: ask-7" {
		t.Fatalf("before opening: %+v", got)
	}
	in.Seen["7"] = at.Add(time.Second)
	if got := ForYou(in); len(got) != 0 {
		t.Fatalf("after opening: %+v", got)
	}
}

func TestMentionsNameAPersonByWholeLabel(t *testing.T) {
	labels := func(p Person) []string { return []string{string(p), "ken-" + string(p)} }
	got := Mentions("Ask @Mia and @ken-ana-b, not @Anaconda or Ken.", []Person{"Mia", "Ana", "Ken"}, labels)
	if len(got) != 1 || got[0] != "Mia" {
		t.Fatalf("mentions %v, want Mia", got)
	}
}
