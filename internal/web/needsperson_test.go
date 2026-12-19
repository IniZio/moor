package web

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnAgentAtATerminalPromptNeedsItsStarterAndWaitsForEveryoneElse(t *testing.T) {
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, "Overwrite package-lock.json? (y/N)")}}}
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
		v.markHeld()
		v.markPrompt(held, c.viewer)
		if v.Row.needsYou() != c.needs || v.Facts.State != c.word {
			t.Errorf("%s sees the task head as %q, needs you %v", c.viewer, v.Facts.State, v.Row.needsYou())
		}
	}
}

func TestAPromptItemIsNoEndedTaskAndSaysWhatTheTaskPageSays(t *testing.T) {
	held := taskIn("160", domain.Running)
	held.Harness = "claude"
	it := domain.InboxItem{Kind: domain.InboxPrompt, Task: held, Why: "You started this task"}
	c := (&server{}).cardOf(context.Background(), it, personNames{}, start)
	c.What = c.happened()
	if c.ended() || c.Head != "claude needs you." || c.What != "claude needs you." || c.Tag != "Needs you" || c.Href != "/tasks/160" {
		t.Errorf("card %+v", c)
	}
	if got := inboxSummary(it); got != "needs you in the terminal · You started this task" {
		t.Errorf("summary %q", got)
	}
}
