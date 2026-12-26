package task_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestAStartsSaidLineIsOpenAndNotTypedTwice(t *testing.T) {
	h := newHarness(t)
	said := domain.Said{By: "kai@example.com", Name: "Kai", Text: "fix the login copy", Ref: "C1/1.0/1.0", URL: "https://x.slack.com/archives/C1/p10"}.Line("EvONE")
	out := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: h.repo, Prompt: said.Text, By: said.By, Said: &said}))
	if out.Task.Prompt != "fix the login copy" || out.Task.StartedBy != "kai@example.com" {
		t.Fatalf("task %+v, want Kai's prompt started by Kai", out.Task)
	}
	rows := h.mem.Events("t1")
	m := domain.MentionedIn(rows)
	if m.Typed == nil || !reflect.DeepEqual(m.Typed.MessageData, said) {
		t.Fatalf("mentions %+v, want the said line open and noted as typed, so a reply goes under it", m)
	}
	if held := domain.HeldLines(rows); len(held) != 0 {
		t.Errorf("held lines %+v, want none: the line went in as the prompt and must not be typed again", held)
	}
}
