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

// A start from a said line types it once: the prompt is the line as the agent reads it, which the GitHub start gives,
// and the line's row is noted as gone in, so the runner types nothing after the prompt and the agent gets one
// submission. The reply tool finds the line open, as the one it was typed.
func TestAStartFromASaidLineTypesItOnceAsThePrompt(t *testing.T) {
	h := newHarness(t)
	said := kaiSaid
	out := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: h.repo, By: "mia", Prompt: said.Line(), Said: &said}))
	if out.Task.Prompt != said.Line() || out.Task.StartedBy != "mia" {
		t.Fatalf("task prompt %q, starter %q; want the said line as the prompt by mia", out.Task.Prompt, out.Task.StartedBy)
	}
	rows := h.mem.Events("t1")
	lines := messageRows(rows)
	if len(lines) != 1 || lines[0].Held != "" || lines[0].Origin == nil || *lines[0].Origin != *said.Origin || lines[0].Text != said.Text || lines[0].ID != said.ID {
		t.Fatalf("message rows %+v, want the said line once, with its origin, held for nothing", lines)
	}
	if held := domain.LinesOwed(rows); len(held) != 0 {
		t.Fatalf("the runner is owed %+v after the prompt, want nothing: the line would go in twice", held)
	}
	if m := domain.MentionedIn(rows); m.Typed == nil || m.Typed.ID != said.ID || m.Target() == nil || m.Target().ID != said.ID {
		t.Fatalf("mentions %+v, want the said line open and noted as typed, so the reply tool answers it", m)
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
