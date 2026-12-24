package web

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// cutText writes each row of a cut as the card shows it: a sign column of two characters, and … for a gap.
func cutText(rows []cutRow) []string {
	var out []string
	for _, r := range rows {
		switch {
		case r.Gap:
			out = append(out, "…")
		case r.Kind == domain.DiffAdded:
			out = append(out, "+ "+r.Text)
		case r.Kind == domain.DiffRemoved:
			out = append(out, "- "+r.Text)
		default:
			out = append(out, "  "+r.Text)
		}
	}
	return out
}

// insertedAfter is the diff of a document with each added text put in after the line that holds its marker, and one at
// the end of the document for the marker "".
func insertedAfter(doc string, added map[string]string) []domain.DiffLine {
	var out []domain.DiffLine
	for line := range strings.SplitSeq(strings.TrimSuffix(doc, "\n"), "\n") {
		out = append(out, domain.DiffLine{Kind: domain.DiffSame, Text: line})
		if text, ok := added[line]; ok {
			out = append(out, addedLines(text)...)
		}
	}
	return append(out, addedLines(added[""])...)
}

func addedLines(text string) []domain.DiffLine {
	var out []domain.DiffLine
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if line != "" {
			out = append(out, domain.DiffLine{Kind: domain.DiffAdded, Text: line})
		}
	}
	return out
}

// asCut is every line of a diff as a row, for a test that draws a diff whole.
func asCut(lines []domain.DiffLine) []cutRow {
	out := make([]cutRow, len(lines))
	for i, l := range lines {
		out[i] = cutRow{DiffLine: l}
	}
	return out
}

// seededSettings is the 78 lines of organisation settings that devseed keeps, read from its source so that this test and
// the pictures of the seeded portal have one text.
func seededSettings(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../../cmd/devseed/settingsdoc.go")
	if err != nil {
		t.Fatal(err)
	}
	_, doc, ok := strings.Cut(string(src), "`")
	if !ok {
		t.Fatal("cmd/devseed/settingsdoc.go holds no document")
	}
	doc, _, _ = strings.Cut(doc, "`")
	return doc
}

func TestACutKeepsTheParentKeysOfEachChange(t *testing.T) {
	doc := seededSettings(t)
	if n := strings.Count(doc, "\n"); n != 78 {
		t.Fatalf("the seeded settings have %d lines, want the board's 78", n)
	}
	want := []string{
		"…",
		"  rules:",
		"…",
		"    tracker:",
		"      hosts: [tracker.example.com]",
		"      allow: [\"POST /graphql\"]",
		"+     graphql_mutations: []",
		"      ask: [\"DELETE /**\"]",
		"      credential: tracker-key",
		"…",
		"    backups:",
		"…",
		"      inject:",
		"        header: Authorization",
		"        form: \"Bearer {secret}\"",
		"+   files-host:",
		"+     hosts: [files.example.com, cdn.example.com, uploads.example.com]",
		"+     allow: [\"GET /**\"]",
	}
	got := cutText(diffCut(insertedAfter(doc, map[string]string{
		"    allow: [\"POST /graphql\"]": "    graphql_mutations: []\n",
		"":                               "  files-host:\n    hosts: [files.example.com, cdn.example.com, uploads.example.com]\n    allow: [\"GET /**\"]\n",
	})))
	if len(got) != 18 || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the cut has %d rows, want the 18 of the board:\n%s\nwant\n%s", len(got), strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// docOf marks each line of a document: a leading + for an added line, - for a removed one, a space for one that stayed.
func docOf(rows ...string) []domain.DiffLine {
	var out []domain.DiffLine
	for _, r := range rows {
		k := domain.DiffSame
		switch r[0] {
		case '+':
			k = domain.DiffAdded
		case '-':
			k = domain.DiffRemoved
		}
		out = append(out, domain.DiffLine{Kind: k, Text: r[1:]})
	}
	return out
}

func TestAParentIsFoundOnTheSideOfItsLine(t *testing.T) {
	lines := docOf(
		" rules:",         // 0
		"-  old-name:",    // 1
		"-    hosts: [a]", // 2
		"+  new-name:",    // 3
		"+    hosts: [a]", // 4
		" a:",             // 5
		"-  b:",           // 6
		"   c: 1",
		"+  d:",
		"     e: 2",
	)
	want := []int{-1, 0, 1, 0, 3, -1, 5, 5, 5, 8}
	got := parentOf(lines)
	if len(got) != len(want) {
		t.Fatalf("parents %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d %q has parent %d, want %d (all: %v)", i, lines[i].Text, got[i], want[i], got)
		}
	}
}

func TestBlockTextAndCommentsAreNeverParents(t *testing.T) {
	for _, start := range []string{"run: |", "run: >-", "run: |2+  # keep the lines", "run: >"} {
		lines := docOf(
			" steps:",
			"   - name: build",
			"     "+start,
			"       make",
			"         deeper",
			"       # not a comment",
			"+      make test",
			"     timeout: 5",
		)
		want := []int{-1, 0, 1, 2, 2, 2, 2, 1}
		if got := parentOf(lines); !slices.Equal(got, want) {
			t.Errorf("under %q the parents are %v, want %v", start, got, want)
		}
	}
	lines := docOf(
		" a:",
		"   # a remark",
		"     b: 1",
		"   # another",
		" ",
		" list:",
		"   - |",
		"       text",
		" z: 1",
	)
	want := []int{-1, 0, 0, 0, -1, -1, 5, 6, -1}
	if got := parentOf(lines); !slices.Equal(got, want) {
		t.Errorf("the parents are %v, want %v", got, want)
	}
}

func TestTwoChangesUnderOneKeyShowTheKeyOnce(t *testing.T) {
	lines := docOf(
		" rules:", "   tracker:", "     a: 1", "+    b: 2", "     c: 3", "     d: 4", "     e: 5", "     f: 6", "     g: 7", "+    h: 8", "     i: 9",
	)
	got := cutText(diffCut(lines))
	if n := strings.Count(strings.Join(got, "\n"), "tracker:"); n != 1 {
		t.Errorf("the cut shows tracker: %d times: %q", n, got)
	}
	want := []string{"  rules:", "    tracker:", "      a: 1", "+     b: 2", "      c: 3", "      d: 4", "…", "      f: 6", "      g: 7", "+     h: 8", "      i: 9"}
	if !slices.Equal(got, want) {
		t.Errorf("the cut is %q, want %q", got, want)
	}
}

func TestAGapIsTypedAndARealEllipsisLineIsNot(t *testing.T) {
	lines := docOf(" a", " b", " …", "+x", " d", " e", " f", " g", " h")
	cut := diffCut(lines)
	var gaps int
	real := -1
	for i, r := range cut {
		if r.Gap {
			gaps++
		}
		if r.Text == "…" && !r.Gap {
			real = i
		}
	}
	if gaps != 2 || real < 0 {
		t.Fatalf("the cut %q holds %d typed gaps and the real line at %d, want 2 and a line of the document", cutText(cut), gaps, real)
	}
	page := renderText(t, diffRows(cut, "px-2"))
	if n := strings.Count(page, "data-gap"); n != 2 {
		t.Errorf("the rows draw %d gaps, want 2: %s", n, page)
	}
	if n := strings.Count(page, "…"); n != 3 {
		t.Errorf("the rows draw %d ellipses, want the 2 gaps and the line of the document: %s", n, page)
	}
	drawn(t, "the rows", page, []string{"whitespace-pre-wrap break-words\">…</span>"}, nil)
}

func TestTheTaskPageAskDrawsTheCut(t *testing.T) {
	s := &server{deps: Deps{Settings: diffedSettings{}}}
	var v askView
	s.fillSpecDiff(context.Background(), domain.Task{}, domain.SpecChange{File: domain.SettingsDoc, Base: 33, Text: "x"}, &v)
	if len(v.Cut) != 11 || !v.Cut[5].Gap {
		t.Fatalf("the ask holds %q, want the 4 changed lines with two around each and a gap: 11 rows", cutText(v.Cut))
	}
	v.ID, v.State, v.Spec, v.Base, v.Options = "7", askSpec, "the organisation settings", 33, []string{"Apply", "Drop"}
	var b strings.Builder
	if err := specAsk(runView{}, v).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	drawn(t, "the ask", b.String(), []string{"old host", "new host", "kept line 4", "kept line 35", "data-gap"}, []string{"far line", "kept line 5<", "kept line 34"})
}
