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
func firstChange(lines []domain.DiffLine) diffRow {
	i := slices.IndexFunc(lines, func(l domain.DiffLine) bool { return l.Kind != domain.DiffSame })
	if i < 0 {
		return diffRow{}
	}
	return diffRow(lines[i])
}

// diffExcerpt keeps the changed lines of a diff with two lines around each, and a … for the lines left out, so a card
// shows what a proposal changes and not the whole document.
func diffExcerpt(lines []domain.DiffLine) []domain.DiffLine {
	const around = 2
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == domain.DiffSame {
			continue
		}
		for j := max(i-around, 0); j <= min(i+around, len(lines)-1); j++ {
			keep[j] = true
		}
	}
	if !slices.Contains(keep, true) {
		return lines
	}
	var out []domain.DiffLine
	for i, l := range lines {
		switch {
		case keep[i]:
			out = append(out, l)
		case i == 0 || keep[i-1]:
			out = append(out, domain.DiffLine{Text: "…"})
		}
	}
	return out
}
