package testimpact

import (
	"strconv"
	"strings"
)

// Hunk is one block of a zero-context unified diff: Old lines starting at OldStart were replaced by New lines starting at NewStart.
// A count of zero means a pure insertion or deletion, and the start is the line before it.
type Hunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
	// Removed holds the text of the removed lines, in order.
	Removed []string
}

// ParseHunks reads the hunks of the output of git diff -U0 for one file.
func ParseHunks(diff string) []Hunk {
	var hs []Hunk
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "@@ "):
			if h, ok := parseHeader(l); ok {
				hs = append(hs, h)
			}
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") && len(hs) > 0:
			hs[len(hs)-1].Removed = append(hs[len(hs)-1].Removed, l[1:])
		}
	}
	return hs
}

func parseHeader(l string) (Hunk, bool) {
	f := strings.Fields(l)
	if len(f) < 3 {
		return Hunk{}, false
	}
	oa, oc, ok1 := parseRange(f[1], "-")
	na, nc, ok2 := parseRange(f[2], "+")
	return Hunk{OldStart: oa, OldCount: oc, NewStart: na, NewCount: nc}, ok1 && ok2
}

func parseRange(s, sign string) (start, count int, ok bool) {
	s = strings.TrimPrefix(s, sign)
	a, b, hasCount := strings.Cut(s, ",")
	start, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, false
	}
	if !hasCount {
		return start, 1, true
	}
	count, err = strconv.Atoi(b)
	return start, count, err == nil
}

// OldLines lists the old lines a hunk touches. A pure insertion touches the lines on either side of it.
func (h Hunk) OldLines() []int {
	if h.OldCount == 0 {
		return []int{h.OldStart, h.OldStart + 1}
	}
	out := make([]int, 0, h.OldCount)
	for l := h.OldStart; l < h.OldStart+h.OldCount; l++ {
		out = append(out, l)
	}
	return out
}

// Translate carries a line number across the hunks of a diff from one commit to another. It reports false when the line itself was changed.
func Translate(hunks []Hunk, line int) (int, bool) {
	shift := 0
	for _, h := range hunks {
		switch {
		case h.OldCount > 0 && line >= h.OldStart && line < h.OldStart+h.OldCount:
			return 0, false
		case h.OldCount > 0 && h.OldStart+h.OldCount <= line:
			shift += h.NewCount - h.OldCount
		case h.OldCount == 0 && h.OldStart == line:
			return 0, false
		case h.OldCount == 0 && h.OldStart < line:
			shift += h.NewCount
		}
	}
	return line + shift, true
}
