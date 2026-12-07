package domain

import (
	"strings"
	"testing"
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

func TestMentionsNameAPersonByWholeLabel(t *testing.T) {
	labels := func(p Person) []string { return []string{string(p), "ken-" + string(p)} }
	got := Mentions("Ask @Mia and @ken-ana-b, not @Anaconda or Ken.", []Person{"Mia", "Ana", "Ken"}, labels)
	if len(got) != 1 || got[0] != "Mia" {
		t.Fatalf("mentions %v, want Mia", got)
	}
}
