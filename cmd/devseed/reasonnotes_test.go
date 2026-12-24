package main

import (
	"strings"
	"testing"
)

// reasonOf is the lines of a note after its title.
func reasonOf(note string) []string {
	_, rest, _ := strings.Cut(note, "\n")
	return strings.Split(rest, "\n")
}

func TestTheSeededNotesGiveACardAReasonOfTwoSentencesAndAnotherALongOne(t *testing.T) {
	short := reasonOf(settingsProposalNote)
	if len(short) != 1 || !strings.HasSuffix(short[0], ".") || strings.Count(short[0], ". ") != 1 {
		t.Errorf("the settings proposal's reason is %q, want two sentences on one line", short)
	}
	long := reasonOf(savedTaskProposalNote)
	if len(long) < 3 || len(strings.Join(long, "\n")) < 500 {
		t.Errorf("the saved task proposal's reason is %d lines of %d characters, want three lines or more and 500 characters or more", len(long), len(strings.Join(long, "\n")))
	}
}
