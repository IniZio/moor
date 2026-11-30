package domain_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestWhatAFinishedTaskKeepsAndForHowLong(t *testing.T) {
	ended := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	window := ended.Add(24 * time.Hour)
	grace := ended.Add(domain.EarlierRunKeep)
	task := func(state domain.State, keepUntil time.Time) domain.Task {
		return domain.Task{State: state, EndedAt: ended, KeepUntil: keepUntil}
	}
	cases := map[string]struct {
		task      domain.Task
		newer     bool
		now       time.Time
		wantUntil time.Time
		wantKept  bool
	}{
		"the newest run is kept for its window":                 {task(domain.Done, window), false, ended.Add(23 * time.Hour), window, true},
		"the newest run is released when its window ends":       {task(domain.Done, window), false, window, window, false},
		"an earlier run is kept for the grace":                  {task(domain.Done, window), true, grace.Add(-time.Second), grace, true},
		"an earlier run is released when the grace ends":        {task(domain.Done, window), true, grace, grace, false},
		"an earlier run found after the grace goes at once":     {task(domain.Done, window), true, ended.Add(2 * time.Hour), grace, false},
		"an earlier failed run is released after the grace":     {task(domain.Failed, window), true, grace, grace, false},
		"a run whose window is shorter than the grace":          {task(domain.Done, ended.Add(time.Minute)), true, ended.Add(time.Minute), ended.Add(time.Minute), false},
		"a window with no end is kept for good":                 {task(domain.Done, time.Time{}), false, ended.Add(1000 * time.Hour), time.Time{}, true},
		"an earlier run with no window still ends at the grace": {task(domain.Done, time.Time{}), true, grace, grace, false},
		"a run that ended with no time is not cut short":        {domain.Task{State: domain.Done, KeepUntil: window}, true, ended.Add(time.Hour), window, true},
		"a live task keeps nothing in this sense":               {task(domain.Running, window), false, ended, window, false},
		"a cancelled task keeps nothing":                        {task(domain.Cancelled, window), false, ended, window, false},
	}
	for name, c := range cases {
		if got := c.task.KeptUntil(c.newer); !got.Equal(c.wantUntil) {
			t.Errorf("%s: KeptUntil = %v, want %v", name, got, c.wantUntil)
		}
		if got := c.task.Kept(c.now, c.newer); got != c.wantKept {
			t.Errorf("%s: Kept at %v = %v, want %v", name, c.now, got, c.wantKept)
		}
	}
}

func TestAWindowIsSetWhenATaskEnds(t *testing.T) {
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := map[string]struct {
		from, to domain.State
		window   time.Duration
		want     time.Time
	}{
		"done after a session":                 {domain.Running, domain.Done, day, now.Add(day)},
		"done after the delivery":              {domain.Delivering, domain.Done, day, now.Add(day)},
		"failed in a session":                  {domain.Running, domain.Failed, day, now.Add(day)},
		"failed while it started":              {domain.Starting, domain.Failed, day, now},
		"failed while it started with no time": {domain.Starting, domain.Failed, 0, now},
		"done with no window":                  {domain.Running, domain.Done, 0, time.Time{}},
	}
	for name, c := range cases {
		if got := domain.KeepUntilOnEnd(c.from, c.to, now, c.window); !got.Equal(c.want) {
			t.Errorf("%s: window ends %v, want %v", name, got, c.want)
		}
	}
}

func TestWorkIsTheSupersedeGroupOrTheRepositoryAndPersonOfAPrompt(t *testing.T) {
	repo := domain.Repo{Host: "forge.example", Path: "acme/app"}
	pr := func(spec domain.SpecName, group domain.EventGroup, rev domain.Revision) domain.Task {
		return domain.Task{Repo: repo, StartedBy: "event:forge", Spec: &domain.Spec{Name: spec, File: "x"}, Event: &domain.Event{Source: "forge", Group: group, Rev: rev}}
	}
	prompt := func(by string, r domain.Repo) domain.Task { return domain.Task{Repo: r, StartedBy: domain.Person(by)} }
	same := [][2]domain.Task{
		{pr("review", "pr-9", "a"), pr("review", "pr-9", "b")},
		{prompt("ann", repo), prompt("ann", repo)},
	}
	for _, p := range same {
		if p[0].Work() != p[1].Work() {
			t.Errorf("%+v and %+v are not the same work", p[0].Work(), p[1].Work())
		}
	}
	other := domain.Repo{Host: "forge.example", Path: "acme/api"}
	different := [][2]domain.Task{
		{pr("review", "pr-9", "a"), pr("review", "pr-10", "a")},
		{pr("review", "pr-9", "a"), pr("lint", "pr-9", "a")},
		{prompt("ann", repo), prompt("bo", repo)},
		{prompt("ann", repo), prompt("ann", other)},
		{prompt("ann", repo), pr("review", "pr-9", "a")},
	}
	for _, p := range different {
		if p[0].Work() == p[1].Work() {
			t.Errorf("%+v and %+v are the same work", p[0].Work(), p[1].Work())
		}
	}
}
