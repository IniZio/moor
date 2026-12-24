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

func audience(watches map[Person]Watches, push []Person, named ...Person) Audience {
	return Audience{Watches: watches, Push: func(Repo) []Person { return push }, Named: func(Ask) []Person { return named }}
}

func reachLine(d AskReach) string {
	var parts []string
	for _, r := range d.To {
		parts = append(parts, string(r.Person)+":"+r.Why)
	}
	return strings.Join(parts, " ")
}

func TestAskToReachesWhatInvolvesAPersonAndWhatTheyWatch(t *testing.T) {
	repo, spec := RepoScope(Repo{Host: "github.com", Path: "example-org/shop-web"}), SpecScope("pr-evidence")
	tests := []struct {
		name   string
		task   Task
		aud    Audience
		want   string
		nobody bool
	}{
		{"the starter is reached with nothing set", askTask("", "Mia"), audience(nil, nil), "Mia:started it", false},
		{"an event starter is nobody", askTask("", "event:github"), audience(nil, nil), "", false},
		{"watching the saved task reaches its tasks", askTask("pr-evidence", "Ana"), audience(map[Person]Watches{"Ken": {spec: true}}, nil), "Ana:started it Ken:watching this saved task", false},
		{"watching the repository reaches its tasks", askTask("", "Ana"), audience(map[Person]Watches{"Ken": {repo: true}}, nil), "Ana:started it Ken:watching shop-web", false},
		{"the saved task's watch is the reason when both are watched", askTask("pr-evidence", "Ana"), audience(map[Person]Watches{"Ken": {repo: true, spec: true}}, nil), "Ana:started it Ken:watching this saved task", false},
		{"watching another saved task reaches nothing", askTask("pr-evidence", "Ana"), audience(map[Person]Watches{"Ken": {SpecScope("other"): true}}, nil), "Ana:started it", false},
		{"a starter who watches is told they started it", askTask("", "Ana"), audience(map[Person]Watches{"Ana": {repo: true}}, nil), "Ana:started it", false},
		{"a named person is reached", askTask("", "Mia"), audience(nil, nil, "Ken"), "Ken:named in it Mia:started it", false},
		{
			"nobody covers a spec ask, so it goes to the pushers", askTask("pr-evidence", "event:github"),
			audience(nil, []Person{"Ken", "Mia"}), "Ken:push on shop-web Mia:push on shop-web", true,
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

func TestAWatchersReachNamesWhatTheyWatchSoTheInboxCanStopIt(t *testing.T) {
	task := askTask("pr-evidence", "Ana")
	aud := audience(map[Person]Watches{"Ken": {SpecScope("pr-evidence"): true}}, nil)
	got := aud.AskTo(task, Ask{Text: "?"})
	if r := recipientOf(got, "Ken"); r.Watch != (Watch{Scope: "spec:pr-evidence", Name: "pr-evidence"}) || got.Personal("Ken") {
		t.Fatalf("Ken's reach = %+v, want the saved task's watch and not a personal reason", r)
	}
	if r := recipientOf(got, "Ana"); r.Watch != (Watch{}) || !got.Personal("Ana") {
		t.Fatalf("Ana's reach = %+v, want the starter's own reason", r)
	}
}

func TestMentionsNameNobodyByAnEmptyLabel(t *testing.T) {
	empty := func(Person) []string { return []string{""} }
	for _, text := range []string{"@", "@ decides", "decide @", "a @ b", "@@", "x@"} {
		if got := Mentions(text, []Person{"Ana"}, empty); len(got) != 0 {
			t.Errorf("%q mentions %v, want nobody", text, got)
		}
	}
}

func TestMentionsNameAPersonByWholeLabel(t *testing.T) {
	labels := func(p Person) []string { return []string{string(p), "ken-" + string(p)} }
	got := Mentions("Ask @Mia and @ken-ana-b, not @Anaconda or Ken.", []Person{"Mia", "Ana", "Ken"}, labels)
	if len(got) != 1 || got[0] != "Mia" {
		t.Fatalf("mentions %v, want Mia", got)
	}
}

func TestAProposalOfATaskAServiceStartedReachesWhoeverPushesTheRepository(t *testing.T) {
	push := []Person{"Ken", "Mia"}
	propose := Ask{Kind: AskPropose, Text: "?"}
	tests := []struct {
		name   string
		task   Task
		ask    Ask
		want   string
		nobody bool
	}{
		{"a service starter cannot decide, so the pushers are asked", askTask("pr-evidence", ServicePerson("nightly")), propose, "Ken:push on shop-web Mia:push on shop-web", true},
		{"the automation user cannot decide either", askTask("pr-evidence", "agent"), propose, "Ken:push on shop-web Mia:push on shop-web", true},
		{"a named starter is asked as before", askTask("pr-evidence", "Ana"), propose, "Ana:started it", false},
		{"an event starter is asked as before", askTask("pr-evidence", "event:github"), propose, "Ken:push on shop-web Mia:push on shop-web", true},
		{"a spec revert of a service starter's task goes to the pushers too", askTask("pr-evidence", ServicePerson("nightly")), Ask{Kind: AskSpecRevert, Text: "?"}, "Ken:push on shop-web Mia:push on shop-web", true},
		{"a question of a service starter's task still reaches that starter", askTask("pr-evidence", ServicePerson("nightly")), Ask{Kind: AskQuestion, Text: "?"}, "service:nightly:started it", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := audience(nil, push).AskTo(tc.task, tc.ask)
			if line := reachLine(got); line != tc.want || got.Nobody != tc.nobody {
				t.Fatalf("to = %q nobody=%v, want %q nobody=%v", line, got.Nobody, tc.want, tc.nobody)
			}
		})
	}
}

func TestOnlyAStarterWhoDecidesWaitsOnAProposalAndAnEventStarterOnNothing(t *testing.T) {
	tests := []struct {
		by       Person
		proposal bool
		question bool
	}{
		{"Ana", true, true},
		{"github.com/42", true, true},
		{ServicePerson("nightly"), false, true},
		{"agent", false, true},
		{"event:github", false, false},
		{"", false, false},
	}
	for _, tc := range tests {
		task := askTask("", tc.by)
		if got := task.StarterAnswers(AskPropose); got != tc.proposal {
			t.Errorf("%q answers a proposal = %v, want %v", tc.by, got, tc.proposal)
		}
		if got := task.StarterAnswers(AskQuestion); got != tc.question {
			t.Errorf("%q answers a question = %v, want %v", tc.by, got, tc.question)
		}
	}
}
