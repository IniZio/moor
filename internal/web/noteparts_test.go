package web

import (
	"slices"
	"strings"
	"testing"
)

func TestANoteSplitsIntoItsTitleAndItsReason(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, head string
		reason           []string
	}{
		{"one line", "Open the files host", "Open the files host", nil},
		{"two lines", "Open the files host\nThe report links files kept there", "Open the files host", []string{"The report links files kept there"}},
		{"blank lines between and after", "Open the files host\n\nThe report links files.\n\n  \nIt reads them once a day.\n\n", "Open the files host", []string{"The report links files.", "It reads them once a day."}},
		{"blank lines before the title", "\n\n  Open the files host\nBecause of the report", "Open the files host", []string{"Because of the report"}},
		{"a question mark stays in the title", "Why open it? The report needs it\nIt links files", "Why open it? The report needs it", []string{"It links files"}},
		{"each later line is trimmed", "Title\n   indented reason   \r\nnext", "Title", []string{"indented reason", "next"}},
		{"empty", "  \n ", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			head, reason := noteParts(tc.text)
			if head != tc.head || !slices.Equal(reason, tc.reason) {
				t.Errorf("noteParts(%q) = %q, %q; want %q, %q", tc.text, head, reason, tc.head, tc.reason)
			}
		})
	}
}

func TestTheFoldOfAReasonCutsAtAWordAndALineBreakStartsARow(t *testing.T) {
	t.Parallel()
	n := reasonRowChars
	// words are nine letters and a space, so a word ends one character before each multiple of ten.
	words := func(count int) string { return strings.TrimSpace(strings.Repeat("abcdefghi ", count)) }
	lastWordEnd := func(cut int) int { return cut - cut%10 - 1 }
	tests := []struct {
		name   string
		reason []string
		want   int
	}{
		{"no reason", nil, -1},
		{"one short line", []string{"Because of the report"}, -1},
		{"a line of exactly six rows", []string{strings.Repeat("a", 6*n)}, -1},
		{"six lines of a word each are six rows", []string{"a", "b", "c", "d", "e", "f"}, -1},
		{"a line of six rows and a character is seven", []string{strings.Repeat("a", 6*n+1)}, 4 * n},
		{"seven short lines start seven rows and the cut is the end of the fourth", []string{"a", "b", "c", "d", "e", "f", "g"}, 7},
		{"a cut inside a word moves back to the end of the word before it", []string{words(30)}, lastWordEnd(4 * n)},
		{"a word that ends on the cut stays whole", []string{strings.Repeat("a", 4*n) + " " + strings.Repeat("b", 2*n)}, 4 * n},
		{"a word longer than the rows is cut inside itself", []string{strings.Repeat("a", 7*n)}, 4 * n},
		{"a line with a second row counts its rows and the next line starts after it", []string{strings.Repeat("a", n+1), strings.Repeat("b", n+1), strings.Repeat("c", n+1), "d"}, 2*(n+1) + 1},
		{"characters count, not bytes", []string{strings.Repeat("é", 7*n)}, 4 * n},
		{"six rows of characters of two bytes are six rows", []string{strings.Repeat("é", 6*n)}, -1},
		{"a cut steps back at most a row to end a word", []string{"See " + strings.Repeat("a", 300)}, 4 * n},
		{"a cut keeps an accent with its letter", []string{strings.Repeat("e", 4*n) + "\u0301" + strings.Repeat("e", 3*n)}, 4*n - 1},
		{"a cut keeps the marks of a Thai letter with it", []string{strings.Repeat("ก", 4*n-2) + "กี่" + strings.Repeat("ก", 3*n)}, 4*n - 2},
		{"any white space ends a word", []string{strings.Repeat("a", 4*n-5) + "\t" + strings.Repeat("b", 3*n)}, 4*n - 5},
		{"a cut keeps a joined emoji whole", []string{strings.Repeat("a", 4*n-2) + "\U0001F468\u200d\U0001F469\u200d\U0001F467" + strings.Repeat("a", 3*n)}, 4*n - 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := reasonFold(tc.reason); got != tc.want {
				t.Errorf("reasonFold of %d lines of %d characters = %d, want %d", len(tc.reason), len([]rune(strings.Join(tc.reason, "\n"))), got, tc.want)
			}
		})
	}
}
