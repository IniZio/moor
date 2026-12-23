package web

import (
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// armProposalsView is the proposals the tasks of one arm of a Try kept, first kept first.
type armProposalsView struct{ Rows []armProposalRow }

// armProposalRow is one kept proposal. Target is the repository of a change of files, in mono with no address, or the
// name of the saved task or repository settings it edits, with TargetHref. Text and Paths are empty when the reader
// does not see the repository, and Paths for an edit.
type armProposalRow struct {
	Title              string
	Target, TargetHref string
	Text, Paths        string
	Seen               bool
}

// armProposalsOf draws the kept proposals. A change of files goes to the organisation home, repo, and shows its text
// and paths only when the reader sees repo. saved names the saved task of a task file and gives its address.
func armProposalsOf(kept []domain.KeptProposal, repo string, seen bool, saved func(file string) (name, href string)) armProposalsView {
	rows := make([]armProposalRow, len(kept))
	for i, p := range kept {
		rows[i] = armProposalRowOf(p, repo, seen, saved)
	}
	return armProposalsView{Rows: rows}
}

func armProposalRowOf(p domain.KeptProposal, repo string, seen bool, saved func(file string) (name, href string)) armProposalRow {
	switch {
	case p.Spec != nil && p.Spec.File == "":
		return armProposalRow{Title: "Edit of repository settings", Target: "Repository settings", TargetHref: "/repositories", Text: p.Text, Seen: true}
	case p.Spec != nil:
		name, href := saved(p.Spec.File)
		return armProposalRow{Title: "Edit of saved task", Target: name, TargetHref: href, Text: p.Text, Seen: true}
	case !seen:
		return armProposalRow{Title: changeTitle(len(p.Files)), Target: repo}
	}
	paths := make([]string, len(p.Files))
	for i, f := range p.Files {
		paths[i] = f.Path
	}
	return armProposalRow{Title: changeTitle(len(p.Files)), Target: repo, Text: p.Text, Paths: strings.Join(paths, ", "), Seen: true}
}

func changeTitle(n int) string {
	if n == 1 {
		return "Change of 1 file"
	}
	return fmt.Sprintf("Change of %d files", n)
}
