package web

import (
	"regexp"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

type cutRow struct {
	domain.DiffLine
	Gap bool
}

const cutAround = 2

// diffCut keeps each changed line, two lines around it and the parent keys of every kept line. A gap row stands for
// two or more lines left out, as a gap costs the row the one line it hides would take.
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
	for {
		keepParents(keep, parents)
		if !keepLonely(keep) {
			return keep, true
		}
	}
}

func keepParents(keep []bool, parents []int) {
	for i := len(keep) - 1; i >= 0; i-- {
		if keep[i] && parents[i] >= 0 {
			keep[parents[i]] = true
		}
	}
}

func keepLonely(keep []bool) bool {
	kept := false
	for i := range keep {
		if !keep[i] && (i == 0 || keep[i-1]) && (i == len(keep)-1 || keep[i+1]) {
			keep[i], kept = true, true
		}
	}
	return kept
}

var (
	blockStart  = regexp.MustCompile(`(?:^|:|-)\s+[|>][0-9+-]*\s*$`)
	lineComment = regexp.MustCompile(`(?:^|\s)#.*`)
)

// depthOf counts one more for a list item, so that a key is shallower than the `- ` lines at its own indent.
func depthOf(text string) int {
	_, rest, cols := splitIndent(text)
	if rest == "-" || strings.HasPrefix(rest, "- ") {
		cols++
	}
	return cols
}

// keyColumn is where block text ends, as YAML ends it at the node that owns the text: a key after any `- `, or a bare item.
func keyColumn(text string) int {
	_, rest, cols := splitIndent(text)
	for strings.HasPrefix(rest, "- ") {
		item := strings.TrimLeft(rest[1:], " ")
		if strings.HasPrefix(item, "|") || strings.HasPrefix(item, ">") {
			break
		}
		cols += len(rest) - len(item)
		rest = item
	}
	return cols
}

func parentOf(lines []domain.DiffLine) []int {
	f := parentFinder{parents: make([]int, len(lines)), depths: make([]int, len(lines)), blockColumn: -1}
	for i, l := range lines {
		f.line(i, l)
	}
	return f.parents
}

type parentFinder struct {
	parents, depths []int
	added, removed  []int
	blockColumn     int
}

func (f *parentFinder) line(i int, l domain.DiffLine) {
	text := strings.TrimSuffix(l.Text, "\r")
	f.parents[i], f.depths[i] = -1, depthOf(text)
	_, rest, cols := splitIndent(text)
	if rest == "" {
		return
	}
	inBlock := f.blockColumn >= 0 && cols > f.blockColumn
	if !inBlock {
		f.blockColumn = -1
	}
	if l.Kind == domain.DiffRemoved {
		f.parents[i] = nearest(f.removed, f.depths, f.depths[i])
	} else {
		f.parents[i] = nearest(f.added, f.depths, f.depths[i])
	}
	if inBlock || !canParent(text, rest) {
		return
	}
	if blockStart.MatchString(lineComment.ReplaceAllString(rest, "")) {
		f.blockColumn = keyColumn(text)
	}
	if l.Kind != domain.DiffRemoved {
		f.added = push(f.added, f.depths, i)
	}
	if l.Kind != domain.DiffAdded {
		f.removed = push(f.removed, f.depths, i)
	}
}

func canParent(text, rest string) bool {
	mark := text == "---" || text == "..." || strings.HasPrefix(text, "--- ") || strings.HasPrefix(text, "... ")
	return !mark && !strings.HasPrefix(rest, "#")
}

func push(stack, depths []int, i int) []int {
	for len(stack) > 0 && depths[stack[len(stack)-1]] >= depths[i] {
		stack = stack[:len(stack)-1]
	}
	return append(stack, i)
}

func nearest(stack, depths []int, depth int) int {
	for j := len(stack) - 1; j >= 0; j-- {
		if depths[stack[j]] < depth {
			return stack[j]
		}
	}
	return -1
}
