package web

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// longLines is a proposal's diff with what a phone cuts: a line of a host list wider than the screen, one word with no
// space in it, a line whose indent YAML means, one indented as deep as the text is wide, a tab, and the lines that have no
// indent or no text at all.
var longLines = []domain.DiffLine{
	{Kind: domain.DiffSame, Text: "  files-host:"},
	{Kind: domain.DiffRemoved, Text: "    hosts: [files.example.com]"},
	{Kind: domain.DiffAdded, Text: "    hosts: [files.example.com, cdn.example.com, uploads.example.com]"},
	{Kind: domain.DiffAdded, Text: "    token: " + strings.Repeat("abcdef0123456789", 8)},
	{Kind: domain.DiffAdded, Text: strings.Repeat(" ", 60) + "deep: [one.example.com, two.example.com]"},
	{Kind: domain.DiffAdded, Text: "\ttabbed: [a.example.com, b.example.com]"},
	{Kind: domain.DiffSame, Text: "files:"},
	{Kind: domain.DiffSame, Text: ""},
	{Kind: domain.DiffSame, Text: "      "},
}

// columnsOf is how many characters wide an indent is drawn: a space is one and a tab runs to the next multiple of 8.
func columnsOf(indent string) int {
	n := 0
	for _, c := range indent {
		if c == '\t' {
			n += 8 - n%8
		} else {
			n++
		}
	}
	return n
}

// lacks fails for each of rules that class does not hold.
func lacks(t *testing.T, what string, l domain.DiffLine, class, why string, rules ...string) {
	t.Helper()
	for _, rule := range rules {
		if !strings.Contains(class, rule) {
			t.Errorf("%s: the line %q lacks %s, so %s: %q", what, l.Text, rule, why, class)
		}
	}
}

// lineRow matches a sign, then the one run of text that holds the indent, when there is one, and the rest of the line,
// with nothing between the indent and the text.
func lineRow(indent, rest string) *regexp.Regexp {
	pat := `<span class="([^"]*)">(\+|-|)</span>\s?<span class="([^"]*)"( style="--c:(\d+);")?>`
	if indent != "" {
		pat += `<span class="([^"]*)">` + regexp.QuoteMeta(html.EscapeString(indent)) + `</span>`
	}
	return regexp.MustCompile(pat + `<span class="([^"]*)">` + regexp.QuoteMeta(html.EscapeString(rest)) + `</span></span>`)
}

// inContainer fails when the row that holds a line is no container, as the cap of an indent is measured on its row.
func inContainer(t *testing.T, what string, l domain.DiffLine, page, row string) {
	t.Helper()
	m := regexp.MustCompile(`<div class="([^"]*)"[^>]*>\s*` + regexp.QuoteMeta(row)).FindStringSubmatch(page)
	if m == nil {
		t.Errorf("%s: the line %q does not open a row of its own", what, l.Text)
		return
	}
	lacks(t, what, l, m[1], "the cap of its indent is not measured on its row", "@container")
}

// wholeLines fails for each line of lines that html draws other than as a sign in a column of its own and then one run
// of text: the indent in a span of its own that never wraps, whose width the row holds in columns, and the rest of the
// line in a span that wraps at spaces and breaks inside a word that has none. The indent and the text together are the
// line, nothing sits between them, and the text starts with no space.
func wholeLines(t *testing.T, what, page string, lines []domain.DiffLine) {
	t.Helper()
	for _, l := range lines {
		rest := strings.TrimLeft(l.Text, " \t")
		indent := l.Text[:len(l.Text)-len(rest)]
		m := lineRow(indent, rest).FindStringSubmatch(page)
		if m == nil {
			t.Errorf("%s: the line %q is not a sign, then its indent %q in a span of its own, then its text %q with nothing between", what, l.Text, indent, rest)
			continue
		}
		lacks(t, what, l, m[1], "its sign does not keep its width", "flex-none")
		lacks(t, what, l, m[3], "its wrapped rows do not start under its indent", "min-w-0", "flex-1", "hang-indent")
		lacks(t, what, l, m[len(m)-1], "it is cut at the edge", "whitespace-pre-wrap", "break-words")
		inContainer(t, what, l, page, m[0])
		if indent == "" {
			if m[5] != "" {
				t.Errorf("%s: the line %q has no indent but holds %s columns", what, l.Text, m[5])
			}
			continue
		}
		keepsIndent(t, what, l, indent, m[5], m[6])
	}
}

// keepsIndent fails when the row holds the wrong width for the indent or the indent's span can wrap or is not cut.
func keepsIndent(t *testing.T, what string, l domain.DiffLine, indent, cols, class string) {
	t.Helper()
	if want := strconv.Itoa(columnsOf(indent)); cols != want {
		t.Errorf("%s: the indent of %q is %s columns wide, the row holds %q", what, l.Text, want, cols)
	}
	lacks(t, what, l, class, "the indent wraps or is not cut at its cap", "whitespace-pre", "inline-block", "overflow-hidden", "indent-0", "w-hang")
	if strings.Contains(class, "wrap") {
		t.Errorf("%s: the indent of %q may wrap: %q", what, l.Text, class)
	}
}

func TestEveryOpenedLineOfAProposalOnItsCardWrapsWithItsSignBesideAndTheClosedLineStaysOne(t *testing.T) {
	page := renderText(t, inboxDiff(inboxCard{AskID: "7", Version: "Version 1 → 2", Diff: asCut(longLines)}))
	wholeLines(t, "the card", page, longLines)
	drawn(t, "the card", page, []string{"truncate", "Show all lines of the change"}, nil)
}

func TestEveryOpenedLineOfAProposalInTheAskPanelOfATaskWrapsWithItsSignBeside(t *testing.T) {
	page := renderText(t, specAsk(runView{}, askView{ID: "7", State: askSpec, Base: 1, Cut: asCut(longLines), Options: []string{"Apply", "Drop"}}))
	wholeLines(t, "the ask panel", page, longLines)
}
