package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ended is a task of a pull request that ended ago before now, with the keep window the portal gives it.
func ended(id string, pr domain.EventGroup, state domain.State, ago time.Duration) domain.Task {
	t := fromSpec(seeded(id, 0, state, ""), "PR evidence")
	t.Event.Group = pr
	t.EndedAt = time.Now().Add(-ago).UTC().Truncate(time.Second)
	t.KeepUntil = t.EndedAt.Add(24 * time.Hour)
	t.CreatedAt = t.EndedAt.Add(-time.Minute)
	return t
}

func at(t time.Time) string { return t.UTC().Format("Jan 2, 15:04") }

func TestARunPageSaysHowLongTheContainersAreKeptAndAnEarlierRunsAreRemoved(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	older := ended("1", "pr-90", domain.Done, 2*time.Hour)
	newest := ended("2", "pr-90", domain.Done, 10*time.Minute)
	otherPR := ended("3", "pr-91", domain.Done, 2*time.Hour)
	noSession := ended("4", "pr-92", domain.Failed, 5*time.Minute)
	noSession.KeepUntil = noSession.EndedAt
	live := fromSpec(seeded("5", 9, domain.Running, ""), "PR evidence")
	live.Event.Group = "pr-93"
	a.seed(older, newest, otherPR, noSession, live)

	removed := func(t time.Time) string { return "Containers removed " + at(t) + ". A message starts it again." }
	kept := func(t time.Time) string { return "Containers kept until " + at(t) + " for follow-up." }
	const reopen = "A message starts it again, and the agent reads the conversation so far first. Files it never pushed are gone."
	for id, want := range map[string]struct{ line, page string }{
		"1": {removed(older.EndedAt.Add(domain.EarlierRunKeep)), reopen},
		"2": {kept(newest.KeepUntil), kept(newest.KeepUntil) + "</span>"},
		"3": {kept(otherPR.KeepUntil), kept(otherPR.KeepUntil) + "</span>"},
		"4": {removed(noSession.EndedAt), removed(noSession.EndedAt)},
	} {
		a.do(get("Mia", "/tasks/"+id+"/activity")).has(t, http.StatusOK, want.page)
		a.do(get("Mia", "/api/tasks/"+id)).has(t, http.StatusOK, `"containers":"`+want.line+`"`)
	}
	page, snapshot := a.do(get("Mia", "/tasks/5")), a.do(get("Mia", "/api/tasks/5"))
	page.has(t, http.StatusOK)
	page.lacks(t, "Containers kept", "Containers removed")
	snapshot.has(t, http.StatusOK)
	snapshot.lacks(t, "containers")
}

func TestAPromptRunOfThePersonIsAnEarlierRunOnceTheyStartAnother(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	mine := seeded("1", 0, domain.Done, "Mia")
	mine.EndedAt = time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	mine.KeepUntil = mine.EndedAt.Add(24 * time.Hour)
	next := seeded("2", 5, domain.Starting, "Mia")
	next.CreatedAt = mine.CreatedAt.Add(time.Minute)
	a.seed(mine, next)
	a.do(get("Mia", "/api/tasks/1")).has(t, http.StatusOK, "Containers removed "+at(mine.EndedAt.Add(domain.EarlierRunKeep))+". A message starts it again.")
}

func TestTheAgentAndBoxTabsOfARunWhoseBoxWasRemovedAreGoneAndTheirAddressesOpenActivity(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seed(ended("1", "pr-90", domain.Done, 2*time.Hour), ended("2", "pr-90", domain.Done, 10*time.Minute))
	for _, part := range []string{"box", "agent"} {
		gone := a.do(get("Mia", "/tasks/1/"+part))
		if gone.code != http.StatusSeeOther || gone.header.Get("Location") != "/tasks/1/activity" {
			t.Fatalf("/tasks/1/%s answers %d to %q", part, gone.code, gone.header.Get("Location"))
		}
	}
	a.do(get("Mia", "/tasks/1/activity")).lacks(t, `data-tab="box"`, `data-part="box"`, `data-tab="agent"`, `data-part="agent"`, `id="tin"`)
	a.do(get("Mia", "/tasks/2/box")).has(t, http.StatusOK, `data-tab="box"`, `<div class="mo-run-pane" data-part="box">`)
}
