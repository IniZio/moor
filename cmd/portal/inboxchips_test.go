package main

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// cardOf is the waiting card of the page that holds text, so a test reads one card and not the whole list.
func cardOf(t *testing.T, body, text string) string {
	t.Helper()
	for _, card := range strings.Split(body, "<section data-card")[1:] {
		if strings.Contains(card, text) {
			return card
		}
	}
	t.Fatalf("no card holds %q in %s", text, body)
	return ""
}

func TestAnEndedTasksCardShowsTheOutputChipsTheTaskRowsShow(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	a.seed(endedAt("51", 1, domain.Done, "Mia"), endedAt("52", 2, domain.Done, "Mia"), endedAt("53", 3, domain.Failed, "Mia"))
	a.play("51",
		outputRow(t0, "pull_request", pr12, "Fix checkout", false),
		outputRow(t0.Add(time.Second), "branch_push", branch, "fix-links", false),
		publishedRow(t0.Add(2*time.Second), 1))
	a.play("52", outputRow(t0, "pull_request", pr13, "Try it", true))
	body := inboxOf(a, "Mia").body

	one := cardOf(t, body, "Prompt of 51")
	for _, want := range []string{`data-out="pr">PR #12</span>`, `data-out="pg">Result page</span>`} {
		if !strings.Contains(one, want) {
			t.Errorf("task 51's card lacks %s: %s", want, one)
		}
	}
	if two := cardOf(t, body, "Prompt of 52"); !strings.Contains(two, `data-out="pr">Draft PR #13</span>`) {
		t.Errorf("a draft pull request says so on the card: %s", two)
	}
	if none := cardOf(t, body, "Prompt of 53"); strings.Contains(none, "data-out=") {
		t.Errorf("a task that produced nothing has no chip: %s", none)
	}
	if strings.Count(body, "data-out=") != 3 {
		t.Errorf("the page has %d chips, want PR #12, Result page and Draft PR #13", strings.Count(body, "data-out="))
	}
}
