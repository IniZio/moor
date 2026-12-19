package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const promptScreen = "Overwrite package-lock.json? (y/N)"

func TestAnAgentAtATerminalPromptNeedsItsStarterAndWaitsForEveryoneElse(t *testing.T) {
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, promptScreen)}}}
	held := taskIn("160", domain.Running)
	for _, c := range []struct {
		viewer domain.Person
		needs  bool
		word   string
	}{{"Mia", true, "Needs you"}, {"Ana", false, "Waiting"}} {
		ctx := context.WithValue(context.Background(), personKey{}, c.viewer)
		rows := []rowView{{ID: "160", Group: domain.GroupRunning}}
		s.markHeldRows(ctx, []domain.TaskListing{{Task: held}}, rows)
		if rows[0].needsYou() != c.needs || rows[0].stateWord() != c.word || (rows[0].Wait == "") == c.needs {
			t.Errorf("%s sees the row %+v as %q", c.viewer, rows[0], rows[0].stateWord())
		}
		v := runView{WaitsFor: s.waitsFor(ctx, held)}
		v.Tag = waitTag(v.WaitsFor)
		v.markHeld()
		v.markPrompt(held, c.viewer)
		if v.Row.needsYou() != c.needs || v.Facts.State != c.word || (v.Tag == "needs you") != c.needs {
			t.Errorf("%s sees the task head as %q tagged %q, needs you %v", c.viewer, v.Facts.State, v.Tag, v.Row.needsYou())
		}
	}
}

func TestAPromptSaysWhomTheAgentWaitsForAndMarksItOnlyForThem(t *testing.T) {
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, promptScreen)}}}
	held := taskIn("160", domain.Running)
	held.Harness, held.StartedBy = "claude", "mia"
	unstarted := held
	unstarted.StartedBy = ""
	for _, c := range []struct {
		name       string
		task       domain.Task
		viewer     domain.Person
		head, more string
		glyph, tag string
	}{
		{"the starter", held, "mia", "claude needs you.", "It shows a question only a person can answer. Reply in the terminal. Messages for claude wait until then.", "mo-needs", "needs you"},
		{"another viewer", held, "ken", "claude is waiting for mia to answer in the terminal.", "Messages for claude wait until then.", "waiting", ""},
		{"anyone, when no person started it", unstarted, "ken", "claude needs you.", "It shows a question only a person can answer. Reply in the terminal. Messages for claude wait until then.", "waiting", "needs you"},
	} {
		ctx := context.WithValue(context.Background(), personKey{}, c.viewer)
		v := s.waitsFor(ctx, c.task)
		if v == nil || v.Head != c.head || v.More != c.more || v.Text != personWaitText || v.Screen != promptScreen || waitTag(v) != c.tag {
			t.Errorf("%s reads %+v", c.name, v)
			continue
		}
		html := renderText(t, waitBox(runView{WaitsFor: v}))
		if !strings.Contains(html, c.glyph) || strings.Contains(html, "mo-needs") != (c.viewer == "mia") {
			t.Errorf("%s sees the notice %s", c.name, html)
		}
	}
}

func TestAPromptItemIsNoEndedTaskAndOpensTheTasksTerminal(t *testing.T) {
	held := taskIn("160", domain.Running)
	held.Harness = "claude"
	it := domain.InboxItem{Kind: domain.InboxPrompt, Task: held, Why: "You started this task"}
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, promptScreen)}}}
	c := s.cardOf(context.Background(), it, personNames{}, start)
	c.What = c.happened()
	if c.ended() || c.Head != "claude needs you." || c.What != "claude is waiting at a terminal prompt" || c.Tag != "Needs you" {
		t.Errorf("card %+v", c)
	}
	if c.Href != "/tasks/160/agent" || c.Open != "Answer in the terminal" || c.Screen != promptScreen {
		t.Errorf("the card opens %q as %q under %q", c.Href, c.Open, c.Screen)
	}
	if got := inboxSummary(it); got != "needs you in the terminal · You started this task" {
		t.Errorf("summary %q", got)
	}
}
