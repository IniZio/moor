package main

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	pr12     = "https://github.com/example-org/shop-web/pull/12"
	pr13     = "https://github.com/example-org/shop-web/pull/13"
	comment1 = "https://github.com/example-org/shop-web/pull/12#issuecomment-901"
	branch   = "https://github.com/example-org/shop-web/tree/fix-links"
)

func outputRow(at time.Time, kind, link, title string, draft bool) domain.EventRow {
	b, _ := json.Marshal(domain.OutputData{Kind: domain.OutputKind(kind), URL: link, Title: title, Draft: draft})
	return row(at, domain.KindOutput, string(b))
}

func publishedRow(at time.Time, version int) domain.EventRow {
	b, _ := json.Marshal(domain.PublishedData{Version: version, Line: "Done", EntryURL: "/pages/x/v" + string(rune('0'+version)) + "/"})
	return row(at, domain.KindPublished, string(b))
}

// seedProduced stores five ended tasks that left different things: 1 a pull request, a comment on it and two
// result pages, 2 a draft pull request, 3 only a branch, 4 only a result page, and 5 nothing.
func seedProduced(a *app) {
	a.t.Helper()
	a.seed(seeded("1", 1, domain.Done, "Mia"), seeded("2", 2, domain.Done, "Mia"), seeded("3", 3, domain.Done, "Mia"),
		seeded("4", 4, domain.Done, "Mia"), seeded("5", 5, domain.Done, "Mia"))
	a.play("1",
		outputRow(t0, "pull_request", pr12, "Fix checkout", true),
		publishedRow(t0.Add(time.Second), 1),
		outputRow(t0.Add(2*time.Second), "comment", comment1, "", false),
		outputRow(t0.Add(3*time.Second), "pull_request", pr12, "Fix checkout", false),
		publishedRow(t0.Add(4*time.Second), 2))
	a.play("2", outputRow(t0, "pull_request", pr13, "Try it", true))
	a.play("3", outputRow(t0, "branch_push", branch, "fix-links", false))
	a.play("4", publishedRow(t0, 1))
}

// rowHTML is the list row of task id in a page of the list.
func rowHTML(t *testing.T, body, id string) string {
	t.Helper()
	return between(t, body, `<tr id="row-`+id+`" data-row`, "</tr>")
}

// hasChip tells whether a row holds an output chip of the kind that says text.
func hasChip(row, kind, text string) bool {
	return strings.Contains(row, `data-out="`+kind+`"`) && strings.Contains(row, text+"</span>")
}

func TestATaskRowShowsAtMostTwoPillsThePullRequestAndTheResultPage(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	page := a.do(get("Mia", "/tasks"))
	page.has(t, http.StatusOK)
	one := rowHTML(t, page.body, "1")
	for _, want := range []string{`data-out="pr"`, `PR #12</span>`, `data-out="pg"`, `Result page</span>`} {
		if !strings.Contains(one, want) {
			t.Errorf("task 1's row lacks %s: %s", want, one)
		}
	}
	if strings.Contains(one, "Comment") || strings.Count(one, "data-out=") != 2 {
		t.Errorf("task 1 made a pull request, a comment on it and pages, and its row keeps two pills: %s", one)
	}
	if !hasChip(rowHTML(t, page.body, "2"), "pr", "Draft PR #13") {
		t.Errorf("a draft pull request says so: %s", rowHTML(t, page.body, "2"))
	}
	if !hasChip(rowHTML(t, page.body, "4"), "pg", "Result page") {
		t.Errorf("a task with only a result page shows its pill: %s", rowHTML(t, page.body, "4"))
	}
	if strings.Contains(rowHTML(t, page.body, "5"), "data-out=") {
		t.Errorf("a task that produced nothing has no pill: %s", rowHTML(t, page.body, "5"))
	}
	frag := a.do(hx(get("Mia", "/api/tasks")))
	frag.has(t, http.StatusOK, `data-out="pr"`, `PR #12</span>`)
}

func TestABranchPushShowsOnTheRunPageAndNotAsARowChip(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	if row3 := rowHTML(t, a.do(get("Mia", "/tasks")).body, "3"); strings.Contains(row3, "out ") || strings.Contains(row3, "branch") {
		t.Errorf("a branch push is not a row chip: %s", row3)
	}
	strip := between(t, a.do(get("Mia", "/tasks/3")).body, `id="outs"`, `<p class="os-conversation-status"`)
	for _, want := range []string{"branch fix-links", `href="` + branch + `"`} {
		if !strings.Contains(strip, want) {
			t.Errorf("the produced line lacks %q: %s", want, strip)
		}
	}
}

// sandboxWord finds the word in text a person reads, and not in the iframe attribute of the same name.
var sandboxWord = regexp.MustCompile("(?i)>[^<]*sandbox")

func TestSummaryOpensWithProducedAndSaysNothingLeftTheBoxWhenNoneDid(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	a.seedRun("6")
	body := a.do(get("Mia", "/tasks/1")).body
	strip := between(t, body, `id="outs"`, `<p class="os-conversation-status"`)
	for _, want := range []string{`>Pull request #12</span>`, `href="` + pr12 + `"`, `>Comment on #12</span>`, `>Result page v2</span>`, `href="/tasks/1/result"`} {
		if !strings.Contains(strip, want) {
			t.Errorf("the produced line lacks %q: %s", want, strip)
		}
	}
	if strings.Contains(strip, "Draft pull request") {
		t.Errorf("the pull request was marked ready: %s", strip)
	}
	a.do(get("Mia", "/tasks/2")).has(t, http.StatusOK, `>Draft pull request #13</span>`)
	a.do(get("Mia", "/tasks/5")).has(t, http.StatusOK, `>Nothing left the Box.</span>`)
	live := a.do(get("Mia", "/tasks/6"))
	live.has(t, http.StatusOK)
	live.lacks(t, "Nothing has left the Box yet.", `href="/tasks/6/result"`)
	for _, id := range []string{"1", "5", "6"} {
		if body := a.do(get("Mia", "/tasks/"+id)).body; sandboxWord.MatchString(body) {
			t.Errorf("task %s says sandbox: screens say Box", id)
		}
	}
}
