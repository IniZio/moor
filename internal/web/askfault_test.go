package web

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// undeliveredShown is every place a person or an agent reads why answer a did not reach the agent: the ask the API
// returns, the run page's note, the Inbox's Done line and the ask tools' answer.
func undeliveredShown(got jsonAsk, a domain.Ask) []string {
	return []string{got.Undelivered, answeredNote(a, personNames{}, ""), doneText(a), answeredText(a)}
}

// An answer whose typing fails with a fault that holds an internal address is kept as not sent, in plain words, and
// no place that shows the ask shows the address.
func TestAnAnswerNotTypedForAFaultSaysWhyInPlainWordsWithNoAddress(t *testing.T) {
	q := &questions{list: []domain.Ask{{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue}}}
	got := answerAs(t, askServer(t, askDeps(q, &keyboard{err: errors.New(aFault)})), "Mia", "answer", "yes")
	if got.Delivery != "failed" || got.Undelivered != conversation.AgentUnreached {
		t.Errorf("the answer reads as %q because %q, want failed because %q", got.Delivery, got.Undelivered, conversation.AgentUnreached)
	}
	noAddress(t, undeliveredShown(got, q.at(0)))
}

// An answer sent through a replica this one cannot reach is kept as not sent, saying so, and no place that shows the
// ask shows that replica's address.
func TestAnAnswerThroughAReplicaThatIsGoneShowsNoAddress(t *testing.T) {
	q := &questions{list: []domain.Ask{{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue}}}
	got := answerAs(t, askServer(t, askDeps(q, farTerms{holder: "http://127.0.0.1:1"})), "Mia", "answer", "yes")
	if got.Delivery != "failed" || !strings.Contains(got.Undelivered, "cannot reach it") {
		t.Errorf("the answer reads as %q because %q, want failed because the replica cannot be reached", got.Delivery, got.Undelivered)
	}
	for _, r := range undeliveredShown(got, q.at(0)) {
		if strings.Contains(r, "127.0.0.1") {
			t.Errorf("the row %q shows a replica's address", r)
		}
	}
}
