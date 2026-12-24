package web

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// reasonText is a reason as the one text that draws it: a line for each paragraph, which the page keeps as lines.
func reasonText(reason []string) string { return strings.Join(reason, "\n") }

// noteParts is a proposal's note as its title, the first line, and its reason, each later line with text.
func noteParts(text string) (head string, reason []string) {
	head = domain.FirstLine(text)
	_, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
	for l := range strings.SplitSeq(rest, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			reason = append(reason, l)
		}
	}
	return head, reason
}
