package domain

import (
	"regexp"
	"slices"
	"strings"
)

// movedPrefixes start the lines moor types to the agent itself, which show as their own cards or not at all: an ask's
// answer, a proposal's decision, the desk's lines for a restart, a reopen and a prompt too long to paste, a Box
// command's end, the end of the tasks a task started, a slot given back, the review prompt, a revive that cut a turn and
// a change of hands on the screen.
var movedPrefixes = []string{
	"Dropped: a person dropped your proposal", "Not applied: ", "Applied: ", "[desk] ", "Your task is in /share/prompt.md",
	CommandEndPrefix, StartsEndedPrefix, SlotBackLine, ReviewOpening, RevivedOpening, ScreenOpening,
	"moor: this task has its machine slot again.", "moor: the machine restarted at ",
}

// ReviewOpening opens the review prompt as moor types it, since the prompt itself is a saved task's own words.
const ReviewOpening = "moor: review step: "

// ReviewLine is the line moor types to ask the agent for its review.
func ReviewLine(prompt string) string { return ReviewOpening + prompt }

var answerLine = regexp.MustCompile(`^moor answer to ask \d+:`)

// typedByMoor says moor itself typed the line to the agent: one of the sentences above or an ask's answer.
func typedByMoor(text string) bool {
	return answerLine.MatchString(text) || slices.ContainsFunc(movedPrefixes, func(p string) bool { return strings.HasPrefix(text, p) })
}

// ByMoor tells the agent log's copy of a line moor typed itself, which no person said. The page, task_read and the
// handover summary read who said a line here, and only here.
func (d MessageData) ByMoor() bool {
	return d.Role == RolePerson && d.Source == SourceTranscript && typedByMoor(strings.TrimSpace(d.Text))
}
