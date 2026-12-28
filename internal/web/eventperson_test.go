package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheAskThatTellsAPrepareEndNamesPrepareAndNoEventKey(t *testing.T) {
	task := taskIn("7", domain.Running)
	line := "Preparing ended: ready on 1 machine."
	preparer := domain.EventPerson("setup")
	asks := []domain.Ask{{
		ID: 9, Task: "7", From: preparer, Key: "prepare-ended@3", Kind: domain.AskQuestion, Text: line, Created: start,
		Answered: true, Answer: "ended", By: preparer, Decision: line, Delivery: domain.AnswerDue,
	}}
	v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
	v.Asks = asksOf(task, asks, personNames{}, start, "")
	var html strings.Builder
	if err := runBody(v, "result").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	body := html.String()
	hasAll(t, body, "ended · Prepare")
	if strings.Contains(body, domain.EventStarterPrefix) {
		t.Errorf("the page shows a raw event key: %s", body)
	}
}

// eventSources is every source the code starts an event person with: the adapters' and the inbound sources, the task
// source, the schedule and the Prepare's.
var eventSources = map[domain.EventSource]string{
	"github": "github event", "slack": "slack event", "portal": "portal event", domain.TaskSource: "task event",
	"schedule": "schedule event", "setup": "Prepare",
}

func TestEveryEventPersonHasWordsOnAPageAndNoRawKey(t *testing.T) {
	t.Parallel()
	n := personNames{}
	for source, want := range eventSources {
		p := domain.EventPerson(source)
		for where, got := range map[string]string{"name": n.of(p), "label": n.label(p), "who": whoOf(domain.Task{StartedBy: p}, n)} {
			if got != want || strings.Contains(got, domain.EventStarterPrefix) {
				t.Errorf("the %s of %q = %q, want %q", where, p, got, want)
			}
		}
	}
}
