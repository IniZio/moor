package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAPromptOfAWatchedEventTaskNeedsItsWatchersAndWaitsForThemForEveryoneElse(t *testing.T) {
	held := taskIn("160", domain.Running)
	held.Harness, held.StartedBy = "claude", domain.EventPerson("github")
	watches := map[domain.Person]domain.Watches{"lee": {domain.RepoScope(held.Repo): true}}
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, promptScreen)}, Notify: watchNotify{watches: watches}}}
	for _, c := range []struct {
		viewer     domain.Person
		head, more string
		tag, word  string
	}{
		{"lee", "claude needs you.", "It shows a question only a person can answer. Reply in the terminal. Messages for claude wait until then.", "needs you", "Needs you"},
		{"ken", "claude is waiting for someone watching shop-web to answer in the terminal.", "Messages for claude wait until then.", "", "Waiting"},
	} {
		ctx := context.WithValue(context.Background(), personKey{}, c.viewer)
		v := s.waitsFor(ctx, held)
		if v == nil || v.Head != c.head || v.More != c.more || waitTag(v) != c.tag {
			t.Errorf("%s reads %+v", c.viewer, v)
			continue
		}
		html := renderText(t, waitBox(runView{WaitsFor: v}))
		if strings.Contains(html, "mo-needs") != (c.viewer == "lee") {
			t.Errorf("%s sees the notice %s", c.viewer, html)
		}
		rows := []rowView{{ID: "160", Group: domain.GroupRunning}}
		s.markHeldRows(ctx, []domain.TaskListing{{Task: held}}, rows)
		run := runView{WaitsFor: v, Tag: waitTag(v)}
		run.markHeld()
		run.markPrompt()
		if rows[0].stateWord() != c.word || run.Facts.State != c.word {
			t.Errorf("%s sees the row as %q and the head as %q", c.viewer, rows[0].stateWord(), run.Facts.State)
		}
	}
}

func TestAWatchersPromptLineSaysTheyWatchTheRepository(t *testing.T) {
	it := domain.InboxItem{Kind: domain.InboxPrompt, Why: "You watch example-org/shop-web", Watch: domain.Watch{Scope: "repo:github.com/example-org/shop-web", Name: "example-org/shop-web"}}
	if got := inboxSummary(it); got != "needs you in the terminal · You watch this repository" {
		t.Errorf("summary %q", got)
	}
}
