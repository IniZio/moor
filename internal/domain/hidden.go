package domain

import (
	"strings"
	"unicode"
)

// Hidden tells whether r shows as nothing, or as other than it is, in the diff a person reads before Apply. Every space
// that prints shows.
func Hidden(r rune) bool { return r != '\t' && !unicode.IsGraphic(r) }

// HiddenWordsLine is the line, counted from 1, of the first line of words that holds a hidden character, 0 for none:
// a proposal's title and reason show on the run page, the inbox and the Slack card, so they hold none.
func HiddenWordsLine(words string) int {
	for i, l := range strings.Split(words, "\n") {
		if strings.ContainsFunc(l, Hidden) {
			return i + 1
		}
	}
	return 0
}

// HiddenAddedLine is the line, counted from 1 in the new text, of the first line diff adds that holds a hidden
// character, 0 for none. A proposal answers only for what it adds, so a character the text already held is let be.
func HiddenAddedLine(diff []DiffLine) int {
	n := 0
	for _, l := range diff {
		if l.Kind == DiffRemoved {
			continue
		}
		n++
		if l.Kind == DiffAdded && strings.ContainsFunc(l.Text, Hidden) {
			return n
		}
	}
	return 0
}
