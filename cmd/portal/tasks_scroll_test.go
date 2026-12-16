package main

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// seedMany stores n done tasks, newest last, two of every three sharing a time, as tasks that an event started together do.
func seedMany(a *app, n int) {
	a.t.Helper()
	var tasks []domain.Task
	for i := 1; i <= n; i++ {
		tk := seeded(fmt.Sprint(i), i/3, domain.Done, "Ken")
		tk.Prompt = fmt.Sprintf("Task number %d", i)
		tasks = append(tasks, tk)
	}
	a.seed(tasks...)
}

var (
	rowIDs    = regexp.MustCompile(`href="/tasks/([^"]+)" data-row`)
	olderHref = regexp.MustCompile(`id="older" href="([^"]+)"`)
)

func idsOf(r reply) []string {
	var out []string
	for _, m := range rowIDs.FindAllStringSubmatch(r.body, -1) {
		out = append(out, m[1])
	}
	return out
}

// olderOf is the query of the Older tasks link of a reply, empty when it has none.
func olderOf(r reply) string {
	m := olderHref.FindStringSubmatch(r.body)
	if m == nil {
		return ""
	}
	_, query, _ := strings.Cut(html.UnescapeString(m[1]), "?")
	return query
}

// loadOlder follows the Older tasks query of first until none is left, as the page's scroll does, and says each task it
// found and how many pages that took. A task starts after the first load, which is newest and so changes no later page.
func loadOlder(t *testing.T, a *app, first reply) (map[string]bool, int) {
	t.Helper()
	seen := map[string]bool{}
	for _, id := range idsOf(first) {
		seen[id] = true
	}
	query, pages := olderOf(first), 1
	started := seeded("9999", 100000, domain.Queued, "Mia")
	started.Prompt = "Started midway"
	a.seed(started)
	for ; query != "" && pages < 6; pages++ {
		page := a.do(hx(get("Mia", "/api/tasks?"+query)))
		page.has(t, http.StatusOK)
		page.lacks(t, `<html`, `id="count"`, `id="n-all"`, "Started midway")
		for _, id := range idsOf(page) {
			if seen[id] {
				t.Errorf("task %s came on two pages", id)
			}
			seen[id] = true
		}
		query = olderOf(page)
	}
	return seen, pages
}

func TestTheTaskListShowsFiftyRowsAndLoadsOlderOnesByCursorUntilNoneAreLeft(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMany(a, 120)
	first := a.do(get("Mia", "/tasks?group=none"))
	first.has(t, http.StatusOK, "120 tasks", `hx-trigger="revealed"`, `hx-swap="outerHTML"`, `>Older tasks</a>`)
	first.lacks(t, "Newest", `name="before"`)
	if got := idsOf(first); len(got) != 50 || got[0] != "120" {
		t.Fatalf("the first page holds %d rows from %v", len(got), got[:1])
	}
	seen, pages := loadOlder(t, a, first)
	if pages != 3 || len(seen) != 120 {
		t.Errorf("%d pages and %d distinct tasks, want 3 and 120", pages, len(seen))
	}
}

func TestWithScriptsOffTheOlderLinkIsAPageThatStartsAfterTheRowsShown(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMany(a, 60)
	query := olderOf(a.do(get("Mia", "/tasks?group=none&q=ken")))
	page := a.do(get("Mia", "/tasks?"+query))
	page.has(t, http.StatusOK, `id="filters"`, `name="q" value="ken"`, "60 tasks")
	if got := idsOf(page); len(got) != 10 || got[0] != "10" {
		t.Errorf("the page after the first fifty holds %d rows from %v", len(got), got)
	}
	page.lacks(t, `id="older"`, `Give an agent a job on a repository`)
}

func TestSearchAndStateReachTheTasksPastTheRowsLoaded(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMany(a, 90)
	oldest := seeded("1000", -5000, domain.Failed, "Eli")
	oldest.Prompt = "A zebra crossing task"
	a.seed(oldest)
	found := a.do(get("Mia", "/tasks?q=zebra"))
	found.has(t, http.StatusOK, `href="/tasks/1000"`, "1 task")
	failed := a.do(get("Mia", "/tasks?state=failed"))
	if got := idsOf(failed); len(got) != 1 || got[0] != "1000" {
		t.Errorf("the failed tasks = %v, want task 1000 alone though 90 newer ones are done", got)
	}
	failed.has(t, http.StatusOK, "1 task")
	if all := a.do(get("Mia", "/tasks")); !strings.Contains(all.body, "91 tasks") || strings.Contains(all.body, `href="/tasks/1000"`) {
		t.Errorf("the count is the number of tasks, and the oldest is past the first page")
	}
	next := olderOf(a.do(get("Mia", "/tasks?q=task")))
	if !strings.Contains(next, "q=task") || strings.Contains(next, "for=") {
		t.Errorf("the link to the older rows drops the search: %q", next)
	}
}

func TestTheInboxReadsTheOldestEndedTaskOfThePersonWhateverPageIsLoaded(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	seedMany(a, 120)
	mine := seeded("2000", -9000, domain.Done, "Mia")
	mine.EndedAt = time.Now().Add(-time.Minute)
	a.seed(mine)
	all := a.do(get("Mia", "/tasks"))
	all.has(t, http.StatusOK, "121 tasks", `id="inbox-n" hx-get="/inbox/count"`)
	all.lacks(t, `href="/tasks/2000"`, `id="n-you"`)
	inboxOf(a, "Mia").has(t, http.StatusOK, `href="/tasks/2000"`, waiting(1), `id="inbox-n">1<`)
	a.do(get("Mia", "/inbox/count")).has(t, http.StatusOK, `id="inbox-n">1<`)
	a.do(get("Mia", "/api/tasks?for=you")).has(t, http.StatusOK, `"id":"2000"`, `"why":"ended: You started this task"`, `"more":false`)
	if got := a.ids("?for=you"); got != "2000" {
		t.Errorf("for you holds %v, want task 2000 alone", got)
	}
}

func TestTheTaskAPIPagesByCursorAndKeepsItsDefaultPage(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMany(a, 230)
	if all := a.list("Mia", ""); len(all.Tasks) != 200 || !all.More || all.Next == "" {
		t.Fatalf("the default page holds %d tasks, more %v, next %q", len(all.Tasks), all.More, all.Next)
	}
	first := a.list("Mia", "?limit=100")
	second := a.list("Mia", "?limit=100&before="+first.Next)
	third := a.list("Mia", "?limit=100&before="+second.Next)
	if len(first.Tasks) != 100 || len(second.Tasks) != 100 || len(third.Tasks) != 30 || third.More || third.Next != "" {
		t.Fatalf("pages of %d, %d and %d tasks, last more %v next %q", len(first.Tasks), len(second.Tasks), len(third.Tasks), third.More, third.Next)
	}
	if first.Tasks[0].ID != "230" || third.Tasks[29].ID != "1" {
		t.Errorf("the pages run from %s to %s, want 230 to 1", first.Tasks[0].ID, third.Tasks[29].ID)
	}
	for _, q := range []string{"?limit=0x", "?limit=1001", "?before=nope", "?before=12.", "?before=x.9"} {
		a.do(get("Mia", "/api/tasks"+q)).has(t, http.StatusBadRequest)
	}
}

func TestTheInboxHoldsAnAskOfATaskPastTheRowsLoaded(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	seedMany(a, 120)
	a.seed(seeded("2001", -9000, domain.Running, "Mia"))
	a.do(askReq("2001", a.taskToken("2001"), "k1", "Which greeting does the README use?")).has(t, http.StatusOK)
	inboxOf(a, "Mia").has(t, http.StatusOK, `href="/tasks/2001"`, "Which greeting does the README use?", waiting(1))
	a.do(get("Mia", "/api/tasks?for=you")).has(t, http.StatusOK, `"why":"asks: Which greeting does the README use? · You started this task"`)
	if got := a.ids("?for=you"); got != "2001" {
		t.Errorf("for you holds %v, want task 2001 alone", got)
	}
	inboxOf(a, "Ken").has(t, http.StatusOK, waiting(0))
	a.do(get("Ken", "/api/tasks?for=you")).has(t, http.StatusOK, `"tasks":[]`)
	a.do(get("Ken", "/inbox/count")).has(t, http.StatusOK, `id="inbox-n"></span>`)
}
