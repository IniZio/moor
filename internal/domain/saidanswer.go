package domain

import (
	"fmt"
	"slices"
	"strings"
)

// SaidAnswer is the ask a line said in a task's thread answers, and the words that answer it.
type SaidAnswer struct {
	Ask   int64
	Words string
}

// AnsweredByLine is the ask the said line named line answered, and false when it answered none.
func AnsweredByLine(asks []Ask, line string) (Ask, bool) {
	for _, a := range asks {
		if a.Answered && line != "" && a.Line == line {
			return a, true
		}
	}
	return Ask{}, false
}

// ErrDecidingNow refuses a decider that finds another's claim on the ask: the ask stays open, and the other decider
// either answers it or lets its claim go.
var ErrDecidingNow = fmt.Errorf("%w: Someone is deciding this now. Try again in a moment", ErrRefused)

// AnswerSettles is the states where an Answered signal finds its work done: a running task takes an answer and runs on.
var AnswerSettles = []State{Running}

// TakesAnswer tells whether t, in flow, takes an answer as the task service decides it: a task that gave up its slot for
// a person waits for one again, a task the transition table moves on Answered moves, and a task where Answered settles
// stays as it is. Any other task refuses the answer and keeps its question open.
func (t Task) TakesAnswer(flow Flow) bool {
	if t.GaveUpSlot() {
		return true
	}
	if _, err := t.NextOn(flow, Answered); err == nil {
		return true
	}
	return t.Takes(Answered) && slices.Contains(AnswerSettles, t.State) && Handles(flow, Answered)
}

// AnswerOfSaid says whether a line a person said in the thread of task t, in flow, answers one of its asks, as they
// stand now in asks. It does when t takes an answer in its state now, exactly one open ask is a question and the line has
// words: the proposals open beside it are decided by their buttons or in the portal, never by words. Any other line is a
// steer, as it is without this rule.
func AnswerOfSaid(asks []Ask, words string, t Task, flow Flow) (SaidAnswer, bool) {
	words = strings.TrimSpace(words)
	var ask int64
	open := 0
	for _, a := range asks {
		if a.Kind == AskQuestion && a.Open() {
			ask = a.ID
			open++
		}
	}
	if open != 1 || words == "" || !t.TakesAnswer(flow) {
		return SaidAnswer{}, false
	}
	return SaidAnswer{Ask: ask, Words: words}, true
}
