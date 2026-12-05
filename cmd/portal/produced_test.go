package main

import (
	"encoding/json"
	"net/http"
	"net/url"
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
	return between(t, body, `<a class="trow" href="/tasks/`+id+`"`, "</a>")
}

func TestATaskRowShowsAChipForEachPullRequestCommentAndItsNewestPage(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	page := a.do(get("Mia", "/tasks"))
	page.has(t, http.StatusOK)
	one := rowHTML(t, page.body, "1")
	for _, want := range []string{`<span class="chip pr">PR #12</span>`, `<span class="chip comment">comment #12</span>`, `<span class="chip page">page v2</span>`} {
		if !strings.Contains(one, want) {
			t.Errorf("task 1's row lacks %s: %s", want, one)
		}
	}
	if strings.Contains(one, "page v1") || strings.Count(one, "chip pr") != 1 {
		t.Errorf("task 1 shows one chip for the pull request and one for its newest page: %s", one)
	}
	if !strings.Contains(rowHTML(t, page.body, "2"), `<span class="chip pr">draft PR #13</span>`) {
		t.Errorf("a draft pull request says so: %s", rowHTML(t, page.body, "2"))
	}
	if !strings.Contains(rowHTML(t, page.body, "4"), `<span class="chip page">page v1</span>`) {
		t.Errorf("a task with only a result page shows its chip: %s", rowHTML(t, page.body, "4"))
	}
	if strings.Contains(rowHTML(t, page.body, "5"), "chip") {
		t.Errorf("a task that produced nothing has no chip: %s", rowHTML(t, page.body, "5"))
	}
	frag := a.do(hx(get("Mia", "/api/tasks")))
	frag.has(t, http.StatusOK, `<span class="chip pr">PR #12</span>`)
}

func TestABranchPushShowsOnTheRunPageAndNotAsARowChip(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	if row3 := rowHTML(t, a.do(get("Mia", "/tasks")).body, "3"); strings.Contains(row3, "chip") || strings.Contains(row3, "branch") {
		t.Errorf("a branch push is not a row chip: %s", row3)
	}
	strip := between(t, a.do(get("Mia", "/tasks/3")).body, `<div class="box produced">`, "</div>")
	for _, want := range []string{"Produced", "branch fix-links", `href="` + branch + `"`} {
		if !strings.Contains(strip, want) {
			t.Errorf("the Produced strip lacks %q: %s", want, strip)
		}
	}
}

func TestTheProducedFilterKeepsTasksWithAPullRequestAndNothingKeepsThoseWithNone(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	ids := func(query string) string {
		var list struct {
			Tasks []struct {
				ID string `json:"id"`
			} `json:"tasks"`
		}
		got := a.do(get("Mia", "/api/tasks"+query))
		got.has(t, http.StatusOK)
		if err := json.Unmarshal([]byte(got.body), &list); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range list.Tasks {
			out = append(out, it.ID)
		}
		return strings.Join(out, " ")
	}
	for query, want := range map[string]string{
		"":                                      "5 4 3 2 1",
		"?produced=pull_request":                "2 1",
		"?produced=comment":                     "1",
		"?produced=branch_push":                 "3",
		"?produced=none":                        "5 4",
		"?produced=pull_request&started_by=Ken": "",
	} {
		if got := ids(query); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}
	a.do(get("Mia", "/api/tasks?produced=deploy")).has(t, http.StatusBadRequest)

	page := a.do(get("Mia", "/tasks?produced=none"))
	page.has(t, http.StatusOK, `<select name="produced" aria-label="Produced">`, `<option value="none" selected>nothing</option>`,
		`<option value="pull_request">pull request</option>`, `<option value="comment">comment</option>`, `<option value="branch_push">branch</option>`, `2 tasks`)
	form := between(t, page.body, `<form id="filters"`, "</form>")
	if by, produced, state := strings.Index(form, `name="started_by"`), strings.Index(form, `name="produced"`), strings.Index(form, `name="state"`); by > produced || produced > state {
		t.Errorf("Produced sits between Started by and State: %d %d %d", by, produced, state)
	}
	frag := a.do(hx(get("Mia", "/api/tasks?produced="+url.QueryEscape("pull_request"))))
	frag.has(t, http.StatusOK, `href="/tasks/1"`, `href="/tasks/2"`)
	frag.lacks(t, `href="/tasks/3"`, `href="/tasks/5"`)
}

// sandboxWord finds the word in text a person reads, and not in the iframe attribute of the same name.
var sandboxWord = regexp.MustCompile("(?i)>[^<]*sandbox")

func TestSummaryOpensWithProducedAndSaysNothingLeftTheBoxWhenNoneDid(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	seedProduced(a)
	a.seedRun("6")
	body := a.do(get("Mia", "/tasks/1")).body
	strip := between(t, body, `<div class="box produced">`, "</div>")
	for _, want := range []string{"Produced", `>Pull request #12</a>`, `href="` + pr12 + `"`, `>Comment on #12</a>`, `>result page v2</a>`, `href="#result-v2"`} {
		if !strings.Contains(strip, want) {
			t.Errorf("the Produced strip lacks %q: %s", want, strip)
		}
	}
	if strings.Contains(strip, "Draft pull request") {
		t.Errorf("the pull request was marked ready: %s", strip)
	}
	if strings.Index(body, `class="box produced"`) > strings.Index(body, `class="box facts"`) {
		t.Error("Produced comes before the facts")
	}
	a.do(get("Mia", "/tasks/2")).has(t, http.StatusOK, `>Draft pull request #13</a>`)
	a.do(get("Mia", "/tasks/5")).has(t, http.StatusOK, `<span class="muted">Nothing left the Box.</span>`)
	live := a.do(get("Mia", "/tasks/6"))
	live.has(t, http.StatusOK, `<span class="muted">Nothing has left the Box yet.</span>`)
	for _, id := range []string{"1", "5", "6"} {
		if body := a.do(get("Mia", "/tasks/"+id)).body; sandboxWord.MatchString(body) {
			t.Errorf("task %s says sandbox: screens say Box", id)
		}
	}
}
