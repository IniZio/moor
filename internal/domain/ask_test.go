package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestALongAnswerIsCutToOneLineThatSaysSo(t *testing.T) {
	line := Ask{ID: 4, Answer: strings.Repeat("é", maxAnswerLine)}.AnswerLine()
	if !strings.HasPrefix(line, "moor answer to ask 4: éé") || !strings.HasSuffix(line, answerCut) || len(line) > maxAnswerLine+100 || !utf8.ValidString(line) {
		t.Errorf("a long answer became %d bytes ending %q", len(line), line[max(0, len(line)-60):])
	}
}

func proposalOf(file string) Ask { return Ask{ID: 41, Spec: &SpecChange{File: file, Base: 33}} }

func TestEachDocumentOfAProposalHasOneNounThatEverySentenceAboutItUses(t *testing.T) {
	for _, c := range []struct{ file, noun string }{
		{"", "this repository's settings"},
		{"tasks/pr-evidence.yaml", "saved task tasks/pr-evidence.yaml"},
		{OwnSpecDir + "812", "this task's stored prompt"},
		{SettingsDoc, "the organisation settings"},
		{BoxSpecDir + "box-3", "this Box's lines"},
	} {
		a := proposalOf(c.file)
		if got := a.DocNoun(); got != c.noun {
			t.Errorf("the noun of %q is %q, want %q", c.file, got, c.noun)
		}
		for _, line := range []string{a.Decided(ApplyAnswer, 34, AppliedReach{}), a.Decided(StaleAnswer, 35, AppliedReach{})} {
			if !strings.Contains(line, c.noun) {
				t.Errorf("the line %q does not name %q", line, c.noun)
			}
		}
	}
}

func TestADecisionNamesTheVersionSavedAndNeverSaysHowAPluralNounStays(t *testing.T) {
	for _, c := range []struct{ file, apply string }{
		{"", "Applied: v34 of this repository's settings is saved."},
		{"tasks/pr-evidence.yaml", "Applied: v34 of saved task tasks/pr-evidence.yaml is saved, and this run has its access now: Adds read on docs-site."},
		{OwnSpecDir + "812", "Applied: v34 of this task's stored prompt is saved, and this run has its access now: Adds read on docs-site."},
		{SettingsDoc, "Applied: v34 of the organisation settings is saved."},
		{BoxSpecDir + "box-3", "Applied: v34 of this Box's lines is saved."},
	} {
		a := proposalOf(c.file)
		if got := a.Decided(ApplyAnswer, 34, AppliedReach{Grants: []string{"Adds read on docs-site."}}); got != c.apply {
			t.Errorf("an Apply of %q is typed %q, want %q", c.file, got, c.apply)
		}
		if got, want := a.Decided(DropAnswer, 33, AppliedReach{}), "Dropped: a person dropped your proposal, so nothing changed."; got != want {
			t.Errorf("a Drop of %q is typed %q, want %q", c.file, got, want)
		}
	}
	got := proposalOf(SettingsDoc).Decided(StaleAnswer, 35, AppliedReach{})
	if want := "Not applied: the organisation settings moved on to v35 first, so nothing changed; call propose with target settings and no change to read v35 and propose again."; got != want {
		t.Errorf("a stale Apply is typed %q, want %q", got, want)
	}
}
