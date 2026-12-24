package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var reasonElement = regexp.MustCompile(`(?s)<p [^>]*data-reason[^>]*>(.*?)</p>`)

func TestAProposalOfAnArmDrawsItsFirstLineThenItsReasonInOneElementWithItsLineBreaks(t *testing.T) {
	t.Parallel()
	note := "Add the cover filter case? It is new.\nIt covers the filter bar.\n\nIt needs two files."
	html := renderOf(t, armProposalsPanel(armProposalsOf([]domain.KeptProposal{filesProposal(note, "a.md", "b.md")}, "oursky/os-agent", true, savedTaskOf)))
	m := reasonElement.FindAllStringSubmatch(html, -1)
	if len(m) != 1 || m[0][1] != "It covers the filter bar.\nIt needs two files." {
		t.Errorf("the panel holds the reasons %q, want one element holding the lines after the first:\n%s", m, html)
	}
	if !strings.Contains(html, ">Add the cover filter case? It is new.</p>") || strings.Contains(html, "It covers the filter bar.</p><p") {
		t.Errorf("the panel does not draw the first line alone as the title of the note:\n%s", html)
	}
}

func TestAProposalOfAnArmWithAOneLineNoteDrawsNoReason(t *testing.T) {
	t.Parallel()
	html := renderOf(t, armProposalsPanel(armProposalsOf([]domain.KeptProposal{filesProposal("Fix a path.", "a.md")}, "oursky/os-agent", true, savedTaskOf)))
	if m := reasonElement.FindAllString(html, -1); len(m) != 0 || !strings.Contains(html, ">Fix a path.</p>") {
		t.Errorf("a note of one line draws %q:\n%s", m, html)
	}
}

func TestAQuestionStillSplitsAtItsQuestionMarkAndAProposalDoesNot(t *testing.T) {
	t.Parallel()
	text := "Which plan name? Shop or Shop Pro\nThe guide says Shop."
	question := renderOf(t, askText(askView{Text: text}))
	if !strings.Contains(question, ">Which plan name?</h3>") || !strings.Contains(question, ">Shop or Shop Pro</p>") {
		t.Errorf("a question is not split at its question mark:\n%s", question)
	}
	proposal := renderOf(t, askText(askView{Text: text, Proposal: true}))
	if !strings.Contains(proposal, ">Which plan name? Shop or Shop Pro</h3>") || !strings.Contains(proposal, ">The guide says Shop.</p>") {
		t.Errorf("a proposal is not split at its first line:\n%s", proposal)
	}
}
