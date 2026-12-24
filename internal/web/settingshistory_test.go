package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// historyRig is a History page of three saved versions where v2 holds diff, and the page's text for v2's changes.
func historyRig(t *testing.T, diff []domain.DiffLine) (changes string) {
	t.Helper()
	entry := func(n int, d []domain.DiffLine) domain.SettingsEntry {
		return domain.SettingsEntry{SettingsVersion: domain.SettingsVersion{N: n, Text: "text", SavedBy: "Mia"}, Diff: d}
	}
	deps := Deps{Settings: linkSettings{entries: []domain.SettingsEntry{entry(3, nil), entry(2, diff), entry(1, nil)}}}
	code, body := pageAt(t, deps, "/settings/history?version=2")
	if code != 200 {
		t.Fatalf("the History page answers %d", code)
	}
	_, after, ok := strings.Cut(body, `<tr id="diff-2"`)
	if !ok {
		t.Fatalf("the page holds no changes of v2: %s", body)
	}
	changes, _, _ = strings.Cut(after, "</tr>")
	return changes
}

// flatDiff is 40 lines of text with a removed line at 2 and an added line at 20.
func flatDiff() []domain.DiffLine {
	var lines []domain.DiffLine
	for i := range 40 {
		lines = append(lines, domain.DiffLine{Kind: domain.DiffSame, Text: fmt.Sprintf("kept line %d", i)})
	}
	lines[2] = domain.DiffLine{Kind: domain.DiffRemoved, Text: "old host"}
	lines[20] = domain.DiffLine{Kind: domain.DiffAdded, Text: "new host"}
	return lines
}

func TestTheSettingsHistoryCutsAsTheCardDoes(t *testing.T) {
	diff := flatDiff()
	changes := historyRig(t, diff)
	cut := diffCut(diff)
	want := renderText(t, diffRows(cut, "px-2"))
	if !strings.Contains(changes, want) {
		t.Fatalf("the History rows of v2 are not the cut of its diff.\nwant %s\ngot  %s", want, changes)
	}
	gaps := 0
	for _, r := range cut {
		if r.Gap {
			gaps++
		}
	}
	if gaps == 0 {
		t.Fatalf("the test diff leaves no line out: %q", cutText(cut))
	}
	if n := strings.Count(changes, "data-gap"); n != gaps {
		t.Errorf("the page draws %d gap rows, want %d", n, gaps)
	}
	if n := strings.Count(changes, "@container flex min-h-5"); n != len(cut) {
		t.Errorf("the page draws %d rows, want the %d of the cut", n, len(cut))
	}
	for _, old := range []string{"data-sign", "⋯"} {
		if strings.Contains(changes, old) {
			t.Errorf("the page still draws its own row markup %q: %s", old, changes)
		}
	}
}

func TestTheSettingsHistoryKeepsTwoLinesAroundAChange(t *testing.T) {
	changes := historyRig(t, flatDiff())
	for _, kept := range []string{"kept line 18", "kept line 19", "kept line 21", "kept line 22", "kept line 0", "kept line 4"} {
		if !strings.Contains(changes, kept+"<") {
			t.Errorf("the changes of v2 lack %q, two lines around a change", kept)
		}
	}
	for _, left := range []string{"kept line 17<", "kept line 23<", "kept line 24<"} {
		if strings.Contains(changes, left) {
			t.Errorf("the changes of v2 draw %q, past two lines around a change", left)
		}
	}
}

func TestTheSettingsHistoryShowsTheParentKeysOfADeepChange(t *testing.T) {
	doc := []string{
		"rules:",
		"  tracker:",
		"    hosts: [tracker.example.com]",
		"    allow: [\"POST /graphql\"]",
		"    ask: [\"DELETE /**\"]",
		"    credential: tracker-key",
		"    note: one",
		"    note2: two",
		"    note3: three",
		"    note4: four",
		"    note5: five",
	}
	var diff []domain.DiffLine
	for i, l := range doc {
		diff = append(diff, domain.DiffLine{Kind: domain.DiffSame, Text: l})
		if i == 9 {
			diff = append(diff, domain.DiffLine{Kind: domain.DiffAdded, Text: "    graphql_mutations: []"})
		}
	}
	changes := historyRig(t, diff)
	added := strings.Index(changes, "graphql_mutations")
	rules, tracker := strings.Index(changes, ">rules:<"), strings.Index(changes, ">tracker:<")
	if added < 0 || rules < 0 || tracker < rules || added < tracker {
		t.Fatalf("the changes of v2 hold rules: at %d, tracker: at %d and the change at %d, want the two keys above the change in order: %s", rules, tracker, added, changes)
	}
	if strings.Contains(changes, "hosts:") {
		t.Errorf("the changes of v2 draw a line that is neither near the change nor a parent of it: %s", changes)
	}
}
