package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// waiting is a task that waits on a person's answer, which takes one.
var waiting = domain.Task{State: domain.Waiting, Awaits: domain.AwaitsPerson}

func TestAnswerOfSaid(t *testing.T) {
	t.Parallel()
	question := func(id int64) domain.Ask { return domain.Ask{ID: id, Kind: domain.AskQuestion, Text: "Which?"} }
	proposal := func(id int64) domain.Ask {
		return domain.Ask{ID: id, Kind: domain.AskPropose, Spec: &domain.SpecChange{}}
	}
	answered := func(a domain.Ask) domain.Ask { a.Answered = true; return a }
	superseded := func(a domain.Ask) domain.Ask { a.Superseded = true; return a }
	cases := []struct {
		name  string
		asks  []domain.Ask
		words string
		want  domain.SaidAnswer
		ok    bool
	}{
		{"one open question takes the words", []domain.Ask{question(4)}, "use staging", domain.SaidAnswer{Ask: 4, Words: "use staging"}, true},
		{"the words are trimmed", []domain.Ask{question(4)}, "  use staging \n", domain.SaidAnswer{Ask: 4, Words: "use staging"}, true},
		{"an open question beside an open proposal takes the words", []domain.Ask{proposal(3), question(4)}, "use staging", domain.SaidAnswer{Ask: 4, Words: "use staging"}, true},
		{"a question answered before does not count", []domain.Ask{answered(question(2)), question(4)}, "use staging", domain.SaidAnswer{Ask: 4, Words: "use staging"}, true},
		{"a superseded question does not count", []domain.Ask{superseded(question(2)), question(4)}, "use staging", domain.SaidAnswer{Ask: 4, Words: "use staging"}, true},
		{"no ask is a steer", nil, "use staging", domain.SaidAnswer{}, false},
		{"two open questions are a steer", []domain.Ask{question(3), question(4)}, "use staging", domain.SaidAnswer{}, false},
		{"two open questions and a proposal are a steer", []domain.Ask{question(2), proposal(3), question(4)}, "use staging", domain.SaidAnswer{}, false},
		{"only a proposal open is a steer", []domain.Ask{proposal(3)}, "apply", domain.SaidAnswer{}, false},
		{"only answered or superseded questions are a steer", []domain.Ask{answered(question(2)), superseded(question(4))}, "use staging", domain.SaidAnswer{}, false},
		{"a held-out revert is no question", []domain.Ask{{ID: 5, Kind: domain.AskSpecRevert}}, "use staging", domain.SaidAnswer{}, false},
		{"an empty line is a steer", []domain.Ask{question(4)}, "", domain.SaidAnswer{}, false},
		{"a line of spaces is a steer", []domain.Ask{question(4)}, " \t\n ", domain.SaidAnswer{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, ok := domain.AnswerOfSaid(c.asks, c.words, waiting, domain.Threaded)
			if got != c.want || ok != c.ok {
				t.Errorf("AnswerOfSaid = %+v, %v; want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// A line answers only a task the transition table lets take an answer, in its state as it is now. Any other task hears
// the line as a steer, as it does without the rule, so a line is never sent down a road that refuses it.
func TestAnswerOfSaidTakesTheTaskStateFromTheTable(t *testing.T) {
	t.Parallel()
	question := []domain.Ask{{ID: 4, Kind: domain.AskQuestion, Text: "Which?"}}
	cases := []struct {
		state  domain.State
		awaits domain.Awaits
		ok     bool
	}{
		{domain.Waiting, domain.AwaitsPerson, true},
		{domain.Running, domain.AwaitsPerson, true},
		{domain.Waiting, domain.AwaitsParked, true},
		{domain.Waiting, domain.AwaitsIdle, false},
		{domain.Waiting, domain.AwaitsStarted, false},
		{domain.Queued, domain.AwaitsPerson, false},
		{domain.Starting, domain.AwaitsPerson, false},
		{domain.Delivering, domain.AwaitsPerson, false},
		{domain.Done, domain.AwaitsPerson, false},
		{domain.Failed, domain.AwaitsPerson, false},
		{domain.Unanswered, domain.AwaitsPerson, false},
		{domain.Cancelled, domain.AwaitsPerson, false},
		{domain.Superseded, domain.AwaitsPerson, false},
	}
	for _, c := range cases {
		t.Run(c.state.String()+" "+string(c.awaits), func(t *testing.T) {
			t.Parallel()
			task := domain.Task{State: c.state, Awaits: c.awaits}
			if _, ok := domain.AnswerOfSaid(question, "use staging", task, domain.Threaded); ok != c.ok {
				t.Errorf("a %s task awaiting %s: answers %v, want %v", c.state, c.awaits, ok, c.ok)
			}
		})
	}
}
