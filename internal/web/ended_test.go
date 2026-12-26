package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunPageSaysAReopenEndedWithAnAnswerInTheSession(t *testing.T) {
	rows := (&script{id: "9"}).setUp().publish(min2(2, 0), 1, "Done.").
		state(min2(2, 0), domain.Running, domain.Done, "published version 1").
		state(min2(5, 0), domain.Done, domain.Running, "someone else typed").
		state(min2(7, 0), domain.Running, domain.Done, domain.ReasonAnsweredInSession).rows
	v := buildRun(taskIn("9", domain.Done), rows, start.Add(min2(8, 0)))
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), "Answered in the session; no new version.") {
		t.Errorf("page lacks the end: %s", html.String())
	}
	other := (&script{id: "9"}).setUp().publish(min2(2, 0), 1, "Done.").
		state(min2(2, 0), domain.Running, domain.Done, "published version 1").
		state(min2(5, 0), domain.Done, domain.Running, "someone else typed").
		state(min2(7, 0), domain.Running, domain.Done, domain.ReasonAnsweredNewOutput).rows
	if got := buildRun(taskIn("9", domain.Done), other, start.Add(min2(8, 0))).Ended; got != "Answered in the session; new version of another output." {
		t.Errorf("a new output ends with %q", got)
	}
	idle := (&script{id: "9"}).setUp().state(min2(40, 0), domain.Running, domain.Done, domain.ReasonIdleDone).rows
	if got := buildRun(taskIn("9", domain.Done), idle, start.Add(min2(41, 0))).Ended; got != "Answered in the session, nothing published for 30 min." {
		t.Errorf("an idle end says %q", got)
	}
	again := buildRun(taskIn("9", domain.Done), rows[:len(rows)-1], start.Add(min2(8, 0)))
	if again.Ended != "" {
		t.Errorf("a task ended another way says %q", again.Ended)
	}
}
