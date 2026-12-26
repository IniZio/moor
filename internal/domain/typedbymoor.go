package domain

import (
	"regexp"
	"slices"
	"strings"
)

// movedPrefixes start the lines moor types to the agent itself, which show as their own cards or not at all: an ask's
// answer, a proposal's decision, and the desk's lines for a restart, a reopen and a prompt too long to paste.
var movedPrefixes = []string{"Dropped: a person dropped your proposal", "Not applied: ", "Applied: ", "[desk] ", "Your task is in /share/prompt.md"}

var answerLine = regexp.MustCompile(`^moor answer to ask \d+:`)

// TypedByMoor says moor itself typed the line to the agent: one of the sentences above or an ask's answer.
func TypedByMoor(text string) bool {
	return answerLine.MatchString(text) || slices.ContainsFunc(movedPrefixes, func(p string) bool { return strings.HasPrefix(text, p) })
}
