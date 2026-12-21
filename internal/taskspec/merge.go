package taskspec

import (
	"strings"

	"github.com/epiclabs-io/diff3"
)

// merge applies the lines ours changed from base onto theirs, as git merges. It is clean when no line was changed by both
// sides differently, or next to a line the other side changed; otherwise it gives no text.
func merge(base, ours, theirs string) (merged string, clean bool) {
	var out strings.Builder
	for _, part := range diff3.Diff3Merge(lines(ours), lines(base), lines(theirs), true) {
		if part.Conflict != nil {
			return "", false
		}
		for _, l := range part.Ok {
			out.WriteString(l)
		}
	}
	return out.String(), true
}

// lines splits text keeping each line's newline, so a text with no final newline merges back as it was.
func lines(text string) []string { return strings.SplitAfter(text, "\n") }
