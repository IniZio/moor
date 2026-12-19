package domain_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestOnlyThePersonWhoStartedATaskCanBeToldOfItsTerminalPrompt(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	watched := domain.Audience{Watches: map[domain.Person]domain.Watches{"lee": {domain.RepoScope(repo): true, domain.SpecScope("dependency-check"): true}}}
	event := domain.Task{Repo: repo, StartedBy: domain.EventPerson("github"), Spec: &domain.Spec{Name: "dependency-check"}}
	if domain.CanBeTold(event, watched) {
		t.Error("a task an event started can be told of through a watcher before watcher reach lands")
	}
	if person := (domain.Task{Repo: repo, StartedBy: "mia"}); !domain.CanBeTold(person, domain.Audience{}) {
		t.Error("a task a person started cannot be told of")
	}
}

func TestAStuckReasonLeadsWithItsLineAndKeepsTheScreensLastTwelveLines(t *testing.T) {
	var lines []string
	for i := range 20 {
		lines = append(lines, "line "+strconv.Itoa(i))
	}
	got := strings.Split(domain.StuckFailure(strings.Join(lines, "\n")+"\n"), "\n")
	if len(got) != 14 || got[0] != "nobody answered a terminal prompt" || got[1] != "" || got[2] != "line 8" || got[13] != "line 19" {
		t.Fatalf("reason %q", got)
	}
}

func TestARunningTaskIsDueAtTheEndOfItsTimeAtATerminalPrompt(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	tk := domain.Task{State: domain.Running, StuckUntil: now}
	if !tk.Due(now) || tk.Due(now.Add(-time.Second)) {
		t.Fatal("a running task is not due at its prompt deadline")
	}
	tk.State = domain.Waiting
	if tk.Due(now) {
		t.Fatal("a waiting task is due at a prompt deadline")
	}
}
