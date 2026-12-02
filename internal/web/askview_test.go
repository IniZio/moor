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
	v.Asks = asksOf(task, asks, personNames{})
	var html strings.Builder
	if err := summaryPane(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	body := html.String()
	hasAll(t, body, `id="ask-4"`, "The agent proposes a home change", "pull request opened", "Keep the seed data fact.",
		`href="https://github.com/example-org/team-home/pull/12"`, ">pull request #12<", "on branch moor/task-7-k1 of the team home", "Which greeting?")
	if strings.Contains(body, `id="reply-4"`) || strings.Count(body, "Keep the seed data fact.") != 1 {
		t.Errorf("the proposal takes an answer or shows twice: %s", body)
	}
}
