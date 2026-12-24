package web

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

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
