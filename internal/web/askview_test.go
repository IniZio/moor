package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAProposedHomeChangeShowsItsPullRequestAndTakesNoAnswer(t *testing.T) {
	task := taskIn("7", domain.Done)
	asks := []domain.Ask{
		{ID: 3, Kind: domain.AskQuestion, Text: "Which greeting?", Created: start, Answered: true, Answer: "Hello", By: "Mia"},
		{ID: 4, Kind: domain.AskPropose, Text: "Keep the seed data fact.", Created: start, Branch: "moor/task-7-k1", Change: "https://github.com/example-org/team-home/pull/12"},
	}
	v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
	v.Asks = asksOf(task, asks, personNames{}, start, "")
	var html strings.Builder
	if err := runBody(v, "result").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	body := html.String()
	hasAll(t, body, `id="ask-4"`, "The agent proposes a home change", "pull request opened", "Keep the seed data fact.",
		`href="https://github.com/example-org/team-home/pull/12"`, ">pull request #12<", "on branch moor/task-7-k1 of the organisation home", "Which greeting?")
	if strings.Contains(body, `id="reply-4"`) || strings.Count(body, "Keep the seed data fact.") != 1 {
		t.Errorf("the proposal takes an answer or shows twice: %s", body)
	}
}

func TestAHeldOutRevertTakesRevertOrKeepThenShowsItsAnswer(t *testing.T) {
	task := taskIn("7", domain.Done)
	revert := domain.Ask{
		ID: 5, Kind: domain.AskPropose, Text: "Held-out lost: revert 0e41b7a?\n\nHome 0e41b7a passed 0 of 1.", Created: start,
		Branch: "moor/held-out-revert-0e41b7a", Options: []string{domain.RevertAnswer, domain.KeepAnswer},
	}
	render := func(a domain.Ask) string {
		v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
		v.Asks = asksOf(task, []domain.Ask{a}, personNames{}, start, "")
		var html strings.Builder
		if err := runBody(v, "result").Render(context.Background(), &html); err != nil {
			t.Fatal(err)
		}
		return html.String()
	}
	hasAll(t, render(revert), `id="ask-5"`, "Held-out lost: revert 0e41b7a?", "on branch moor/held-out-revert-0e41b7a of the organisation home",
		`data-answer="Revert"`, `data-answer="Keep the change"`)
	revert.Answered, revert.Answer, revert.By = true, domain.KeepAnswer, "Mia"
	body := render(revert)
	hasAll(t, body, "Held-out lost: revert 0e41b7a?", "Keep the change · Mia")
	if strings.Contains(body, "data-answer") {
		t.Errorf("an answered revert still takes an answer: %s", body)
	}
}

func TestAnAnswerThatDidNotReachTheAgentSaysWhyOnTheRunPage(t *testing.T) {
	task := taskIn("7", domain.Running)
	asks := []domain.Ask{{
		ID: 3, Kind: domain.AskQuestion, Text: "Which greeting?", Created: start, Answered: true, Answer: "howdy", By: "Mia",
		Delivery: domain.AnswerUndelivered, Undelivered: "Lee has the keyboard.",
	}}
	v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
	v.Asks = asksOf(task, asks, personNames{}, start, "")
	var html strings.Builder
	if err := runBody(v, "result").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	hasAll(t, html.String(), "howdy · Mia · not sent to the agent: Lee has the keyboard.")
}
