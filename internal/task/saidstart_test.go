package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

var kaiSaid = domain.MessageData{
	Role: domain.RolePerson, Text: "why does checkout fail on this branch?", Source: domain.SourceTyped, ID: "github-comment-555",
	Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: "555", URL: "https://github.com/acme/app/issues/40#issuecomment-555"},
}

// A start from a said line types it once: the prompt is the line, and the line's row holds nothing for the runner to
// type after the prompt, so the agent gets one submission. The reply tool still finds the line open.
func TestAStartFromASaidLineTypesItOnceAsThePrompt(t *testing.T) {
	h := newHarness(t)
	thread := domain.ThreadOf(h.repo, 40)
	said := kaiSaid
	out := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: h.repo, By: "mia", Said: &said, Thread: thread}))
	if out.Task.Prompt != said.Line() || out.Task.Thread != thread || out.Task.StartedBy != "mia" {
		t.Fatalf("task prompt %q, thread %q, starter %q; want the said line as the prompt on %s by mia", out.Task.Prompt, out.Task.Thread, out.Task.StartedBy, thread)
	}
	rows := h.mem.Events("t1")
	lines := messageRows(rows)
	if len(lines) != 1 || lines[0].Held != "" || lines[0].Origin == nil || *lines[0].Origin != *said.Origin || lines[0].Text != said.Text || lines[0].ID != said.ID {
		t.Fatalf("message rows %+v, want the said line once, with its origin, held for nothing", lines)
	}
	if held := domain.LinesOwed(rows); len(held) != 0 {
		t.Fatalf("the runner is owed %+v after the prompt, want nothing: the line would go in twice", held)
	}
	if target := domain.MentionedIn(rows).Target(); target == nil || target.ID != said.ID {
		t.Fatalf("the reply tool answers %+v, want the said line", target)
	}
}

func messageRows(rows []domain.EventRow) []domain.MessageData {
	var lines []domain.MessageData
	for _, r := range rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil {
			lines = append(lines, d)
		}
	}
	return lines
}

func TestARunStartedOnAThreadHoldsIt(t *testing.T) {
	h := newHarness(t)
	thread := domain.ThreadOf(h.repo, 41)
	ev := task.EventInput{ID: "e1", Repo: h.repo, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: "r1"}, Prompt: "p", By: "mia", Thread: thread}
	if got := h.ok(h.svc.StartByEvent(h.ctx(), ev)).Task.Thread; got != thread {
		t.Fatalf("the Run's thread = %q, want %q", got, thread)
	}
}
