package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestADiffExcerptKeepsTheChangedLinesWithTwoLinesAroundThem(t *testing.T) {
	var lines []domain.DiffLine
	for i := range 12 {
		lines = append(lines, domain.DiffLine{Text: string(rune('a' + i))})
	}
	lines[5].Kind = domain.DiffAdded
	var got []string
	for _, l := range diffExcerpt(lines) {
		got = append(got, l.Text)
	}
	if want := "… d e f g h …"; strings.Join(got, " ") != want {
		t.Fatalf("excerpt %q, want %q", strings.Join(got, " "), want)
	}
	if same := diffExcerpt(lines[:3]); !slices.Equal(same, lines[:3]) {
		t.Fatalf("a diff with no change was cut to %v", same)
	}
}

func TestAQuestionIsSplitIntoItsTitleAndItsReason(t *testing.T) {
	for _, tc := range []struct{ text, head, body string }{
		{"Which plan name? The guide says Shop.", "Which plan name?", "The guide says Shop."},
		{"Use the staging bucket\nIt is empty now.", "Use the staging bucket", "It is empty now."},
		{"Hello or howdy?", "Hello or howdy?", ""},
	} {
		if head, body := questionParts(tc.text); head != tc.head || body != tc.body {
			t.Errorf("%q split into %q and %q, want %q and %q", tc.text, head, body, tc.head, tc.body)
		}
	}
}
