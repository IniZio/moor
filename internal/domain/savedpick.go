package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// PickSaved is the saved task a comment starts, of names, and the rest of the comment, which the task takes as its
// first message. A name is picked when the text begins with it, in any case, and the name ends there: the text ends or
// goes on with a character that is no letter and no digit, so "Regression checks" names no "Regression check". Of two
// names that both begin the text, the longer is picked. The rest is what follows the name, less the spaces and
// punctuation between. False when no name begins the text: the whole text is then a prompt.
func PickSaved(text string, names []SpecName) (SpecName, string, bool) {
	text = strings.TrimSpace(text)
	var pick SpecName
	for _, n := range names {
		if len(n) > len(pick) && beginsWithName(text, string(n)) {
			pick = n
		}
	}
	if pick == "" {
		return "", "", false
	}
	rest := strings.TrimLeftFunc(text[len(pick):], func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	return pick, rest, true
}

// beginsWithName tells whether text begins with name, in any case, as a whole name.
func beginsWithName(text, name string) bool {
	if name == "" || len(text) < len(name) || !strings.EqualFold(text[:len(name)], name) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(text[len(name):])
	return len(text) == len(name) || !unicode.IsLetter(next) && !unicode.IsDigit(next)
}
