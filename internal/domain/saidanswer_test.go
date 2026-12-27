package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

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
			got, ok := domain.AnswerOfSaid(c.asks, c.words)
			if got != c.want || ok != c.ok {
				t.Errorf("AnswerOfSaid = %+v, %v; want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}
