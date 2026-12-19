package web

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// The page names the agent, but the task JSON and the MCP replies say what they said before, byte for byte, so a client
// that reads them sees no change.
func TestTheJSONAndMCPKeepTheirWordsWhileThePageNamesTheAgent(t *testing.T) {
	named := taskIn("160", domain.Running)
	named.Harness = "claude"
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, "❯ Yes")}}}
	person := s.waitsFor(context.WithValue(context.Background(), personKey{}, named.StartedBy), named)
	if person == nil || person.Head != "claude needs you." || person.Waits != "Waiting for a reply in the terminal." {
		t.Fatalf("the page's needs_person wait is %+v", person)
	}
	now := time.Date(2026, 12, 5, 22, 30, 0, 0, time.UTC)
	limit := limitView(task.Limit{Host: "api.anthropic.com", Until: now.Add(-time.Hour)}, now.Add(-time.Minute), now, "claude")
	for _, c := range []struct{ got, want string }{
		{jsonWaitingOf(person).Text, "The agent needs you. It shows a question only a person can answer. Reply in the terminal; messages for the agent wait until then."},
		{jsonWaitingOf(limit).Text, "Waiting for the model usage limit to reset. api.anthropic.com reached its usage limit at 22:29 UTC. It was to reset at 21:30 UTC; the wait ends at the agent's next answer from it."},
		{sentText(true, domain.Running, "11", ""), "The agent is not ready for input. Your line goes out once it is."},
		{sentText(false, domain.Done, "11", ""), "Sent. Task #11 runs again once the agent starts on it; a new publish makes the next version."},
		{sentText(false, domain.Running, "11", ""), "Sent to the agent."},
		{askBlock(mcpAsks(named)[0]), "ask 1\tquestion\tsuperseded\n> Which greeting?\nnote: superseded: the agent was relaunched\n"},
		{askBlock(mcpAsks(named)[1]), "ask 2\tquestion\tanswered\n> Hello or howdy?\nnote: howdy · Mia · not sent to the agent: Lee has the keyboard.\n"},
	} {
		if c.got != c.want {
			t.Errorf("an API reply changed:\n got %q\nwant %q", c.got, c.want)
		}
	}
	if got := limit.More; got != "It was to reset at 21:30 UTC; the wait ends at claude's next answer from it." {
		t.Errorf("the page's limit says %q", got)
	}
	if got := sentText(false, domain.Running, "11", "claude"); got != "Sent to claude." {
		t.Errorf("the page's note after Send is %q", got)
	}
}

// mcpAsks are a superseded ask and an answer that did not reach the agent, as ask_list reads them: with no agent name.
func mcpAsks(t domain.Task) []askView {
	return asksOf(t, []domain.Ask{
		{ID: 1, Kind: domain.AskQuestion, Text: "Which greeting?", Created: start, Superseded: true},
		{ID: 2, Kind: domain.AskQuestion, Text: "Hello or howdy?", Created: start, Answered: true, Answer: "howdy", By: "Mia", Delivery: domain.AnswerUndelivered, Undelivered: "Lee has the keyboard."},
	}, personNames{}, start, "")
}
