package web

import (
	"regexp"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// cutRow is one row of a cut diff: a line of the diff, or a gap where lines are left out.
type cutRow struct {
	domain.DiffLine
	Gap bool
}

// cutAround is how many lines a cut keeps on each side of a change.
const cutAround = 2

// diffCut keeps each changed line, two lines around it and the parent keys of every kept line, with a gap row wherever
// kept lines are not next to each other. A diff with no change is kept whole.
func diffCut(lines []domain.DiffLine) []cutRow {
	keep, changed := nearChanges(lines)
	out := make([]cutRow, 0, len(lines))
	for i, l := range lines {
		switch {
		case !changed || keep[i]:
			out = append(out, cutRow{DiffLine: l})
		case i == 0 || keep[i-1]:
			out = append(out, cutRow{Gap: true})
		}
	}
	return out
}

// nearChanges marks each changed line, the lines around it and the parents of each line it marks, and says whether any
// line changed.
func nearChanges(lines []domain.DiffLine) (keep []bool, changed bool) {
	keep = make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == domain.DiffSame {
			continue
		}
		changed = true
		for j := max(i-cutAround, 0); j <= min(i+cutAround, len(lines)-1); j++ {
			keep[j] = true
		}
	}
	if !changed {
		return keep, false
	}
	parents := parentOf(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		if keep[i] && parents[i] >= 0 {
			keep[parents[i]] = true
		}
	}
	return keep, true
}

// blockStart matches a line whose value is block text: | or >, with a chomping or indent mark and a comment after it.
var blockStart = regexp.MustCompile(`(?:^|:|-)\s+[|>][0-9+-]*\s*(?:#.*)?$`)

// depthOf is how deep a line nests: the columns of its indent, and one more for a list item, so that a key is shallower
// than the `- ` lines at its own indent.
func depthOf(text string) int {
	_, rest, cols := splitIndent(text)
	if rest == "-" || strings.HasPrefix(rest, "- ") {
		cols++
	}
	return cols
}

// parentOf is the index of each line's parent, -1 for none: the nearest line above with a smaller depth on the same side
// of the diff. A line of the new text looks among the unchanged and added lines, a removed line among the unchanged and
// removed ones. A comment, a blank line, a document mark and a line of block text are never a parent.
func parentOf(lines []domain.DiffLine) []int {
	f := parentFinder{parents: make([]int, len(lines)), depths: make([]int, len(lines)), blockDepth: -1}
	for i, l := range lines {
		f.line(i, l)
	}
	return f.parents
}

// parentFinder reads a diff top down, keeping for each side the open parents: the lines no later line has closed.
type parentFinder struct {
	parents, depths []int
	added, removed  []int
	// blockDepth is the depth of the line that started block text, -1 outside it.
	blockDepth int
}

func (f *parentFinder) line(i int, l domain.DiffLine) {
	f.parents[i], f.depths[i] = -1, depthOf(l.Text)
	rest := strings.TrimLeft(l.Text, " \t")
	if rest == "" {
		return
	}
	inBlock := f.blockDepth >= 0 && f.depths[i] > f.blockDepth
	if !inBlock {
		f.blockDepth = -1
	}
	if l.Kind == domain.DiffRemoved {
		f.parents[i] = nearest(f.removed, f.depths, f.depths[i])
	} else {
		f.parents[i] = nearest(f.added, f.depths, f.depths[i])
	}
	if inBlock || !canParent(l.Text, rest) {
		return
	}
	if blockStart.MatchString(rest) {
		f.blockDepth = f.depths[i]
	}
	if l.Kind != domain.DiffRemoved {
		f.added = push(f.added, f.depths, i)
	}
	if l.Kind != domain.DiffAdded {
		f.removed = push(f.removed, f.depths, i)
	}
}

// canParent is false for a comment and a document mark.
func canParent(text, rest string) bool {
	mark := text == "---" || text == "..." || strings.HasPrefix(text, "--- ") || strings.HasPrefix(text, "... ")
	return !mark && !strings.HasPrefix(rest, "#")
}

// push puts line i on a side's stack of open parents, over the lines it closes: those as deep as it, or deeper.
func push(stack, depths []int, i int) []int {
	for len(stack) > 0 && depths[stack[len(stack)-1]] >= depths[i] {
		stack = stack[:len(stack)-1]
	}
	return append(stack, i)
}

// nearest is the last line on the stack that is shallower than depth, -1 for none.
func nearest(stack, depths []int, depth int) int {
	for j := len(stack) - 1; j >= 0; j-- {
		if depths[stack[j]] < depth {
			return stack[j]
		}
	}
	return -1
}
