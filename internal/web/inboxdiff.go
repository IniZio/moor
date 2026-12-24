package web

import (
	"slices"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// diffRow is one line of a proposal's diff as the card draws it.
type diffRow domain.DiffLine

func lineOf(l domain.DiffLine) diffRow { return diffRow(l) }

func (d diffRow) sign() string {
	switch d.Kind {
	case domain.DiffAdded:
		return "+"
	case domain.DiffRemoved:
		return "-"
	case domain.DiffSame:
	}
	return ""
}

func (d diffRow) class() string { return diffTone(d.Kind) }

// diffMark is data-diff on a line that was added or removed, for a script and a test to find it.
func diffMark(k domain.DiffKind) templ.Attributes {
	switch k {
	case domain.DiffAdded:
		return templ.Attributes{"data-diff": "added"}
	case domain.DiffRemoved:
		return templ.Attributes{"data-diff": "removed"}
	case domain.DiffSame:
	}
	return nil
}

// firstChange is the first line of the diff that was added or removed, the one the card shows before Show all.
func firstChange(lines []cutRow) diffRow {
	i := slices.IndexFunc(lines, func(l cutRow) bool { return l.Kind != domain.DiffSame })
	if i < 0 {
		return diffRow{}
	}
	return diffRow(lines[i].DiffLine)
}
