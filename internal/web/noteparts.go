package web

import (
	"strings"
	"unicode"
	"unicode/utf8"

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

// reasonRowChars is how many characters one row of a card's reason holds at the width of a phone, 360 px: the mean of the
// rows a wrapped reason drew there, measured over the seeded long reason in Chrome, 42.5 over a card 268 px wide.
const reasonRowChars = 42

// reasonFoldRows is how many rows of a reason show before Show all, and reasonFoldAbove the rows it may fill and show whole.
const (
	reasonFoldRows  = 4
	reasonFoldAbove = 6
)

// reasonHead is the text of a reason before its fold, and reasonRest the text after it.
func reasonHead(reason []string, fold int) string { return string([]rune(reasonText(reason))[:fold]) }

func reasonRest(reason []string, fold int) string { return string([]rune(reasonText(reason))[fold:]) }

// reasonRows is how many rows a line of a reason takes: its characters over a row, and at least one.
func reasonRows(line string) int {
	return max(1, (utf8.RuneCountInString(line)+reasonRowChars-1)/reasonRowChars)
}

// reasonFold is how many characters of a card's reason, as reasonText joins it, show before Show all, and -1 when the
// reason shows whole. It counts a line as its rows, so a line break starts a row, and ends the first rows at the end of a
// word, so a wider card shows the same words in fewer rows.
func reasonFold(reason []string) int {
	total := 0
	for _, l := range reason {
		total += reasonRows(l)
	}
	if total <= reasonFoldAbove {
		return -1
	}
	// The rows before the fold end inside a line, as the reason has more of them than the fold shows.
	shown, left, i := 0, reasonFoldRows, 0
	for ; reasonRows(reason[i]) < left; i++ {
		left -= reasonRows(reason[i])
		shown += utf8.RuneCountInString(reason[i]) + 1
	}
	line := []rune(reason[i])
	if cut := left * reasonRowChars; cut < len(line) {
		return shown + wordEnd(line, cut)
	}
	return shown + len(line)
}

// wordEnd is cut moved back to the white space that ends the word before it, at most a row back. A word longer than a row is
// cut inside itself, before any mark, joiner or variation selector, so the cut parts no character a person sees as one.
func wordEnd(runes []rune, cut int) int {
	for i := cut; i > 0 && i >= cut-reasonRowChars; i-- {
		if unicode.IsSpace(runes[i]) {
			return i
		}
	}
	for cut > 0 && (joinsBefore(runes[cut]) || runes[cut-1] == zeroWidthJoiner) {
		cut--
	}
	return cut
}

const zeroWidthJoiner = '\u200d'

// joinsBefore is whether r draws as one character with the one before it: a mark, a zero width joiner or a variation selector.
func joinsBefore(r rune) bool {
	return r == zeroWidthJoiner || unicode.Is(unicode.M, r) || unicode.Is(unicode.Variation_Selector, r)
}
