package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Outcome is what moor makes of a result word. moor counts, sets a task's check and raises Inbox items by outcome;
// people read the word.
type Outcome string

const (
	OutcomePass Outcome = "pass"
	OutcomeFail Outcome = "fail"
	// OutcomeLook needs a person's eye.
	OutcomeLook Outcome = "look"
	// OutcomeBlocked could not be judged. Its row needs a section headed by its case id that says what unblocks it.
	OutcomeBlocked Outcome = "blocked"
	// OutcomeSkip is not judged here: out of scope, or failing before the change.
	OutcomeSkip Outcome = "skip"
)

// Outcomes are the five outcomes, in the order a spec's schema names them.
var Outcomes = []Outcome{OutcomePass, OutcomeFail, OutcomeLook, OutcomeBlocked, OutcomeSkip}

// Raised says a person should look at a case of this outcome: the rows an Inbox would raise.
func (o Outcome) Raised() bool { return o == OutcomeLook || o == OutcomeBlocked }

// ResultWord is a word a task's case tables write in their Result column, and the outcome it stands for.
type ResultWord struct {
	Word    string
	Outcome Outcome
}

// ResultWords are a task's result words in the order its spec lists them, the order a counts line names them. None
// stands for DefaultResultWords.
type ResultWords []ResultWord

// DefaultResultWords are the words of a task whose spec lists none, as every free prompt's does.
var DefaultResultWords = ResultWords{
	{"Pass", OutcomePass}, {"Fail", OutcomeFail}, {"Looks off", OutcomeLook}, {"Blocked", OutcomeBlocked}, {"Skipped", OutcomeSkip},
}

const (
	// MaxResultWords bounds the words one spec lists.
	MaxResultWords = 20
	// MaxResultWordChars bounds one word.
	MaxResultWordChars = 40
)

// OrDefault is ws, or DefaultResultWords when ws lists none.
func (ws ResultWords) OrDefault() ResultWords {
	if len(ws) == 0 {
		return DefaultResultWords
	}
	return ws
}

// Validate refuses words a case table could not hold or a reader could not tell apart: an empty word, one over
// MaxResultWordChars, one with marks a Result cell drops, one written twice in any case, an unknown outcome, or more
// than MaxResultWords words.
func (ws ResultWords) Validate() error {
	if len(ws) > MaxResultWords {
		return fmt.Errorf("results lists %d words, more than %d", len(ws), MaxResultWords)
	}
	seen := map[string]bool{}
	for _, w := range ws {
		switch {
		case w.Word == "":
			return fmt.Errorf("results has an empty word")
		case utf8.RuneCountInString(w.Word) > MaxResultWordChars:
			return fmt.Errorf("the result word %q is longer than %d characters", w.Word, MaxResultWordChars)
		case cellText(w.Word) != w.Word || strings.Contains(w.Word, "|"):
			return fmt.Errorf("the result word %q is not plain text: write it without emoji, stars, pipes or extra spaces", w.Word)
		case seen[strings.ToLower(w.Word)]:
			return fmt.Errorf("the result word %q is listed twice", w.Word)
		case !slices.Contains(Outcomes, w.Outcome):
			return fmt.Errorf("the result word %q stands for %q, which is not one of %s", w.Word, w.Outcome, outcomeList())
		}
		seen[strings.ToLower(w.Word)] = true
	}
	return nil
}

// find is the word of ws that text is, in any case.
func (ws ResultWords) find(text string) (ResultWord, bool) {
	for _, w := range ws {
		if strings.EqualFold(w.Word, text) {
			return w, true
		}
	}
	return ResultWord{}, false
}

// List names the words for a person or an agent: "Pass, Fail, Looks off".
func (ws ResultWords) List() string {
	words := make([]string, len(ws))
	for i, w := range ws {
		words[i] = w.Word
	}
	return strings.Join(words, ", ")
}

func outcomeList() string {
	names := make([]string, len(Outcomes))
	for i, o := range Outcomes {
		names[i] = string(o)
	}
	return strings.Join(names, ", ")
}
