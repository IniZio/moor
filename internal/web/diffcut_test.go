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
		" rules:", "   tracker:", "     a: 1", "+    b: 2", "     c: 3", "     d: 4", "     e: 5", "     f: 6", "     g: 7", "     g2: 7", "+    h: 8", "     i: 9",
	)
	got := cutText(diffCut(lines))
	if n := strings.Count(strings.Join(got, "\n"), "tracker:"); n != 1 {
		t.Errorf("the cut shows tracker: %d times: %q", n, got)
	}
	want := []string{"  rules:", "    tracker:", "      a: 1", "+     b: 2", "      c: 3", "      d: 4", "…", "      g: 7", "      g2: 7", "+     h: 8", "      i: 9"}
	if !slices.Equal(got, want) {
		t.Errorf("the cut is %q, want %q", got, want)
	}
}

func TestAGapIsTypedAndARealEllipsisLineIsNot(t *testing.T) {
	lines := docOf(" a0", " a", " b", " …", "+x", " d", " e", " f", " g", " h")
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

type diffedTaskSpecs struct{ TaskSpecService }

func (diffedTaskSpecs) DiffFrom(ctx context.Context, _ string, base int, text string) ([]domain.DiffLine, error) {
	return diffedSettings{}.DiffFrom(ctx, base, text)
}

type diffedRepoSpecs struct{ RepoSpecService }

func (diffedRepoSpecs) DiffFrom(ctx context.Context, _ domain.Repo, base int, text string) ([]domain.DiffLine, error) {
	return diffedSettings{}.DiffFrom(ctx, base, text)
}

func (diffedRepoSpecs) ToolsChanged(context.Context, domain.Repo, int, string) (bool, error) {
	return false, nil
}

func TestTheTaskPageAskDrawsTheCut(t *testing.T) {
	s := &server{deps: Deps{Settings: diffedSettings{}, TaskSpecs: diffedTaskSpecs{}, RepoSpecs: diffedRepoSpecs{}}}
	for _, file := range []string{domain.SettingsDoc, "nightly-check", ""} {
		var v askView
		s.fillSpecDiff(context.Background(), domain.Task{}, domain.SpecChange{File: file, Base: 33, Text: "x"}, &v)
		if len(v.Cut) != 11 || !v.Cut[5].Gap {
			t.Fatalf("the ask of %s holds %q, want the 4 changed lines with two around each and a gap: 11 rows", domain.SpecKindOf(file), cutText(v.Cut))
		}
		v.ID, v.State, v.Spec, v.Base, v.Options = "7", askSpec, specTitle(domain.SpecChange{File: file}), 33, []string{"Apply", "Drop"}
		var b strings.Builder
		if err := specAsk(runView{}, v).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		drawn(t, "the ask of "+string(domain.SpecKindOf(file)), b.String(), []string{"old host", "new host", "kept line 4", "kept line 35", "data-gap"}, []string{"far line", "kept line 5<", "kept line 34"})
	}
}

func TestABlockOfAListItemEndsAtTheColumnOfItsKey(t *testing.T) {
	lines := docOf(
		" steps:",
		" - run: |",
		"     make",
		"   env:",
		"     a: 1", "     b: 1", "     c: 1", "     d: 1", "     e: 1",
		"+    z: 2",
		" - |",
		"   text",
		" - name: x",
	)
	want := []int{-1, 0, 1, 1, 3, 3, 3, 3, 3, 3, 0, 10, 0}
	if got := parentOf(lines); !slices.Equal(got, want) {
		t.Errorf("the parents are %v, want %v", got, want)
	}
	if got := cutText(diffCut(lines)); !slices.Contains(got, "    env:") {
		t.Errorf("the cut %q leaves out env:, the key the change sits under", got)
	}
}

func TestABlockEndsAtTheFirstLineThatIsNotDeeper(t *testing.T) {
	lines := docOf(
		" a:",
		"   run: |",
		"     make",
		"   b:",
		"     c:",
		"+      d: 1",
	)
	want := []int{-1, 0, 1, 0, 3, 4}
	if got := parentOf(lines); !slices.Equal(got, want) {
		t.Errorf("the parents are %v, want %v", got, want)
	}
}

func TestAKeyIsTheParentOfTheItemsAtItsOwnIndent(t *testing.T) {
	lines := docOf(" x: 1", " y: 2", " z: 3", " hosts:", " - a", " - b", "+- c")
	want := []int{-1, -1, -1, -1, 3, 3, 3}
	if got := parentOf(lines); !slices.Equal(got, want) {
		t.Errorf("the parents are %v, want %v", got, want)
	}
}

func TestBlankLinesAndDocumentMarksAreNeverParents(t *testing.T) {
	for _, mark := range []string{"---", "...", "--- # next"} {
		lines := docOf(" "+mark, "   x: 1")
		if got := parentOf(lines); !slices.Equal(got, []int{-1, -1}) {
			t.Errorf("after %q the parents are %v, want [-1 -1]", mark, got)
		}
	}
	for _, blank := range []string{"", "  "} {
		lines := docOf(" a:", "   b: 1", " "+blank, "   c: 2")
		if got := parentOf(lines); !slices.Equal(got, []int{-1, 0, -1, 0}) {
			t.Errorf("around the blank %q the parents are %v, want [-1 0 -1 0]", blank, got)
		}
	}
}

func TestALineEndIsNoPartOfTheLine(t *testing.T) {
	lines := docOf(" ---\r", "   x: 1\r", " rules:\r", "   a:\r", "     b: 1\r", " \r", "     c: 1\r", "+    z: 2\r")
	want := []int{-1, -1, -1, 2, 3, -1, 3, 3}
	if got := parentOf(lines); !slices.Equal(got, want) {
		t.Errorf("the parents are %v, want %v", got, want)
	}
}

func TestACommentNeverStartsBlockText(t *testing.T) {
	lines := docOf(" rules: # see: |", "   a:", "+    e: 1")
	if got := parentOf(lines); !slices.Equal(got, []int{-1, 0, 1}) {
		t.Errorf("the parents are %v, want [-1 0 1]", got)
	}
}

func TestALineLeftOutAloneIsDrawn(t *testing.T) {
	lines := docOf(" a", " b", "+c", " d", " e", " f", " g", " h", "+i", " j")
	got := cutText(diffCut(lines))
	if len(got) != len(lines) || slices.Contains(got, "…") {
		t.Errorf("the cut is %q, want every line and no gap in place of f", got)
	}
}

func TestAGapTellsAScreenReaderLinesAreLeftOut(t *testing.T) {
	page := renderText(t, diffRows([]cutRow{{Gap: true}}, "px-2"))
	drawn(t, "the gap", page, []string{"<span aria-hidden=\"true\">…</span>", "<span class=\"sr-only\">lines left out</span>"}, []string{"data-gap aria-hidden"})
}

func TestALineDrawnInPlaceOfAGapKeepsItsParentKeys(t *testing.T) {
	lines := docOf(
		" a:", "   k1: 1", "   k2: 1", "   k3: 1", " ", " ", "+# note", " ", " ", "   k4: 1", " b:", "   x: 1", "+  y: 2",
	)
	want := []string{"  a:", "…", "  ", "  ", "+ # note", "  ", "  ", "    k4: 1", "  b:", "    x: 1", "+   y: 2"}
	if got := cutText(diffCut(lines)); !slices.Equal(got, want) {
		t.Errorf("the cut is %q, want %q, with a: kept for k4: drawn in place of a gap of one", got, want)
	}
}

func TestALineLeftOutAloneAtEitherEndIsDrawn(t *testing.T) {
	for name, lines := range map[string][]domain.DiffLine{
		"the first line": docOf(" # header", " a: 1", " b: 2", "+c: 3"),
		"the last line":  docOf("+a: 1", " b: 2", " c: 3", " d: 4"),
	} {
		got := cutText(diffCut(lines))
		if len(got) != len(lines) || slices.Contains(got, "…") {
			t.Errorf("with %s left out alone the cut is %q, want every line and no gap", name, got)
		}
	}
}

func TestTheTextOfABareListItemIsNeverAParent(t *testing.T) {
	lines := docOf(" steps:", "   - |", "     if x:", "       echo deep")
	if got := parentOf(lines); !slices.Equal(got, []int{-1, 0, 1, 1}) {
		t.Errorf("the parents are %v, want [-1 0 1 1]", got)
	}
}

func TestAChangedLineIsAParentOnlyOnItsOwnSide(t *testing.T) {
	for name, lines := range map[string][]domain.DiffLine{
		"a removed key does not adopt a line of both sides": docOf(" rules:", "-  old:", "     hosts: [x]"),
		"an added key does not adopt a removed line":        docOf(" rules:", "+  new:", "-    gone: 1"),
	} {
		if got := parentOf(lines); !slices.Equal(got, []int{-1, 0, 0}) {
			t.Errorf("%s: the parents are %v, want [-1 0 0]", name, got)
		}
	}
}

func TestADiffWithNoChangeIsDrawnWhole(t *testing.T) {
	lines := docOf(" a:", "   b: 1", "   c: 2", " d: 3")
	if got := cutText(diffCut(lines)); !slices.Equal(got, cutText(asCut(lines))) {
		t.Errorf("the cut of a diff with no change is %q, want every line and no gap", got)
	}
}
