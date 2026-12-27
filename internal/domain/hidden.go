package domain

import (
	"strings"
	"unicode"
)

// Hidden tells whether r shows as nothing, or as other than it is, in the diff a person reads before Apply. Every space
// that prints shows.
func Hidden(r rune) bool { return r != '\t' && !unicode.IsGraphic(r) }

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
