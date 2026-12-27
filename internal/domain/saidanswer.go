package domain

import "strings"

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

// AnswerOfSaid says whether a line a person said in the thread of a task answers one of the task's asks, as they stand
// now in asks. It does when exactly one open ask is a question and the line has words: the proposals open beside it are
// decided by their buttons or in the portal, never by words. Any other line is a steer, as it is without this rule.
func AnswerOfSaid(asks []Ask, words string) (SaidAnswer, bool) {
	words = strings.TrimSpace(words)
	var ask int64
	open := 0
	for _, a := range asks {
		if a.Kind == AskQuestion && a.Open() {
			ask = a.ID
			open++
		}
	}
	if open != 1 || words == "" {
		return SaidAnswer{}, false
	}
	return SaidAnswer{Ask: ask, Words: words}, true
}
