package main

import (
	"net/http"
	"strings"
	"testing"
)

func homeWithSpecs(t *testing.T) func(*config) {
	return withHome(writeHome(t, map[string]string{
		"tasks/pr-evidence.yaml":      prSpec,
		"tasks/dependency-check.yaml": dependencySpec,
		"tasks/broken.yaml":           "name: x\non:\n  push:\nprompt: p\n",
		"tasks/other.yaml":            otherRepoSpec,
	}))
}

func TestAPersonWithNoTaskGetsThePromiseTheBoxAndExamples(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	r := a.do(get("Mia", "/tasks"))
	r.has(t, http.StatusOK,
		`Give an agent a job on a repository`, `a fresh sandbox with the repository checked out`,
		`What should the agent do?`, `>Start</button>`, `name="repository" value="github.com/example-org/shop-web"`, `example-org/shop-web</span></button>`,
		`aria-controls="sfpanel"`, `aria-label="More options"`, `id="sfpanel"`, `name="harness"`, `>GitHub access</label>`,
		`id="ideas"`, `Explain how sign-in works in this repository`, `Find the flaky tests and say why each one flakes`,
		`Upgrade one outdated dependency and open a pull request`,
		`hx-trigger="task-started from:body, sse:tasks"`, `hx-select="#main"`, `sse-connect="/api/tasks/events?since=`)
	r.lacks(t, `id="filters"`, `id="rows"`, `Search title, repository or person`, `Try one:`, `How it works`, `aria-label="Saved tasks"`, `class="side"`,
		`No tasks yet.`, `aria-label="State"`, `aria-label="Repository"`, "src=\"http", "https://", `<option value="github.com/example-org/shop-web">`)
}

func TestTheTaskBoxExplainsWhenSettingsAllowNoRepository(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	r := a.do(get("Mia", "/tasks"))
	r.has(t, http.StatusOK, "GitHub is not connected yet. Add the GitHub App in ", `<a href="/settings/connections">Connections</a>`, " to pick a repository.")
	r.lacks(t, `id="ideas"`, "There is no repository list yet")
}

func TestStartedTasksShowAsOneColumnOfRowsWithTheirState(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	a.do(startJSON("Mia", "example-org/shop-web", "Add a coupon <b>field</b>\nsecond line")).has(t, http.StatusCreated)
	a.do(startJSON("Ken", "example-org/shop-web", "Fix links")).has(t, http.StatusCreated)
	r := a.do(get("Mia", "/tasks"))
	r.has(t, http.StatusOK, `2 tasks`, `href="/tasks/1"`, `href="/tasks/2"`,
		`Add a coupon &lt;b&gt;field&lt;/b&gt;`, `<span class="mo-mono">example-org/shop-web</span>`, `mo-task-who">Mia</span>`, `mo-task-who">Ken</span>`, `mo-task-age">just now</time>`, `>Queued for a machine</span>`,
		`id="filters"`, `name="q"`, `placeholder="Search title, repository or person"`, `<select id="savedf"`, `>Every saved task</option>`,
		`<option value="/tasks?from=prompt">From a prompt</option>`, `<option value="/tasks?spec=PR+evidence">PR evidence</option>`,
		`<option value="/tasks?spec=Dependency+check">Dependency check</option>`, `tasks/broken.yaml`,
		`hx-trigger="change[target.name], input[target.name=='q'] delay:250ms, submit"`, `hx-get="/api/tasks"`,
		`hx-include="#filters"`, `hx-trigger="sse:tasks, task-started from:body"`, `hx-vals="js:{limit: Math.max(document.querySelectorAll(&#39;#rows [data-row]&#39;).length, 50)}"`)
	r.lacks(t, `<b>field</b>`, `second line`, `No tasks yet.`, `How it works`, `Try one:`, `Give an agent a job on a repository`, `class="side"`, `#1:`, `#2:`, `0s`,
		`aria-label="queued"`, `aria-label="State"`, `aria-label="Repository"`, `aria-label="Started by"`, `aria-label="Produced"`, `class="trow"`)
	if strings.Index(r.body, "Fix links") > strings.Index(r.body, "Add a coupon") {
		t.Error("the newest task is not on top")
	}
	if strings.Index(r.body, `id="newtask"`) > strings.Index(r.body, `id="filters"`) || strings.Index(r.body, `id="filters"`) > strings.Index(r.body, `id="rows"`) {
		t.Error("the page is not the box, then the tabs and search, then the list")
	}
	if form := between(t, r.body, `<form id="filters"`, "</form>"); !strings.Contains(form, `id="savedf"`) || strings.Contains(form, `id="savedf" name=`) {
		t.Errorf("the saved-task choice sits in the filter form and must not be sent with it: %s", form)
	}
}

func TestTheListFragmentCarriesRowsTheCountAndAnEmptyState(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.do(startJSON("Mia", "example-org/shop-web", "One")).has(t, http.StatusCreated)
	a.do(startJSON("Ken", "example-org/shop-web", "Two")).has(t, http.StatusCreated)
	frag := a.do(hx(get("Mia", "/api/tasks?q=ken")))
	frag.has(t, http.StatusOK, `href="/tasks/2"`, `<b id="count" hx-swap-oob="true"`, `>1 task</b>`)
	frag.lacks(t, `<html`, `href="/tasks/1"`)
	empty := a.do(hx(get("Mia", "/api/tasks?q=zebra")))
	empty.has(t, http.StatusOK, "No task matches the search.", `0 tasks`)
	if got := empty.header.Get("Vary"); !strings.Contains(got, "HX-Request") {
		t.Errorf("Vary = %q, the same URL answers JSON and a fragment", got)
	}
	page := a.do(get("Mia", "/tasks?q=ken"))
	page.has(t, http.StatusOK, `name="q" value="ken"`)
}

func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("no %q in %s", from, s)
	}
	rest := s[i+len(from):]
	j := strings.Index(rest, to)
	if j < 0 {
		t.Fatalf("no %q after %q in %s", to, from, s)
	}
	return rest[:j]
}

func TestASpecShowsItsBannerAndOnlyItsTasks(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	seedMixed(a)
	r := a.do(get("Mia", "/tasks?spec=PR+evidence"))
	r.has(t, http.StatusOK, `>PR evidence</h1>`, `tasks/pr-evidence.yaml`,
		`>Starts</span><span>When a pull request is opened or updated on any repository the app is installed on, or by hand</span>`,
		`>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, `>Show evidence for ${{ event.pull_request.html_url }}.</pre>`, `mo-task-who">github event</span>`, `3 tasks`,
		`<option value="/tasks?spec=PR+evidence" selected>PR evidence</option>`)
	r.lacks(t, `What should the agent do?`, `Prompt of 1`, `Dependency check</b>`, `class="side"`)
	d := a.do(get("Mia", "/tasks?spec=Dependency+check"))
	d.has(t, http.StatusOK, `Every Monday at 06:00, UTC, one task per repository, or by hand`, `>Next</span>`, `>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, `<label for="runinput">Repository</label>`,
		`>Check the dependencies.</pre>`, `mo-task-who">Ken</span>`, `1 task`)
	d.lacks(t, `disabled>Run`, `You can also start it by hand.`)
}

func TestASavedTaskPageReadsItsSelfCheckFromTheFileAndGuessesNoSkills(t *testing.T) {
	t.Parallel()
	a := newApp(t, withHome(writeHome(t, map[string]string{"tasks/audit.yaml": `name: Audit
on:
  schedule:
    - cron: "0 6 * * 1"
      timezone: Asia/Hong_Kong
prompt: |
  Read the dependency-audit skill first.
  List the open alerts.
review: |
  Check the list against the dependency-audit skill and the evidence skill.
`}))).withRepos()
	r := a.do(get("Mia", "/tasks?spec=Audit"))
	r.has(t, http.StatusOK, `Every Monday at 06:00, Hong Kong time, one task per repository, or by hand`,
		">Read the dependency-audit skill first.\nList the open alerts.</pre>", `it asks for a self-check`,
		`>Check the list against the dependency-audit skill and the evidence skill.</pre>`)
	r.lacks(t, `Skills it calls`, `>evidence</span>`)
}

func TestABrokenSpecShowsItsProblemInsteadOfAList(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	b := a.do(get("Mia", "/tasks?spec=tasks/broken.yaml"))
	b.has(t, http.StatusOK, `tasks/broken.yaml`, `unknown key`, `role="alert"`, `href="/tasks">← All tasks</a>`)
	b.lacks(t, `id="rows"`, `>Start</button>`)
	o := a.do(get("Mia", "/tasks?spec=Other+repo"))
	o.has(t, http.StatusOK, `>Other repo</h1>`, `example-org/other is not a repository the app is installed on. An organisation owner can add it by installing the app there.`, `id="rows"`)
	gone := a.do(get("Mia", "/tasks?spec=Old+spec"))
	gone.has(t, http.StatusOK, `>Old spec</h1>`, `No saved task has this name any more.`, `No tasks yet.`)
}

func TestFromAPromptListsOnlyPersonStartedTasks(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	seedMixed(a)
	r := a.do(get("Mia", "/tasks?from=prompt"))
	r.has(t, http.StatusOK, `What should the agent do?`, `5 tasks`, `mo-task-who">Mia</span>`, `<option value="/tasks?from=prompt" selected>From a prompt</option>`)
	r.lacks(t, `github event`, `#1:`)
	a.do(get("Mia", "/tasks?from=nope")).has(t, http.StatusBadRequest)
}

func TestStartingFromTheBoxAnswersWithToastsAndAFreshBox(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	ok := a.do(hx(startForm("Mia", "github.com/example-org/shop-web", "Add a coupon")))
	ok.has(t, http.StatusOK, "Started task #1 on example-org/shop-web.", `id="notes"`, `id="newtask"`, `hx-swap-oob="true"`)
	if ok.header.Get("HX-Trigger") != "task-started" {
		t.Errorf("HX-Trigger = %q, the list must refresh at once", ok.header.Get("HX-Trigger"))
	}
	ok.lacks(t, "Add a coupon")
	for _, c := range []struct{ repo, prompt, toast string }{
		{"github.com/example-org/shop-web", "  ", "Write what the agent should do first."},
		{"github.com/example-org/other", "go", "example-org/other is not a repository the app is installed on. An organisation owner can add it by installing the app there."},
	} {
		bad := a.do(hx(startForm("Mia", c.repo, c.prompt)))
		bad.has(t, http.StatusUnprocessableEntity, c.toast, `id="notes"`)
		bad.lacks(t, `id="newtask"`)
		if bad.header.Get("HX-Reswap") != "none" || bad.header.Get("HX-Trigger") != "" {
			t.Errorf("a refused start must leave the page as it is: %v", bad.header)
		}
	}
	if got := a.list("Mia", ""); len(got.Tasks) != 1 {
		t.Errorf("%d tasks, want 1", len(got.Tasks))
	}
}

func TestARunPageStandsInForEveryTask(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMixed(a)
	p := a.do(get("Mia", "/tasks/1"))
	p.has(t, http.StatusOK, "Prompt of 1", "#1", "example-org/shop-web", `data-state="queued"`, ">Queued</span>")
	a.do(get("Mia", "/tasks/1/activity")).has(t, http.StatusOK, "from a prompt")
	s := a.do(get("Mia", "/tasks/6"))
	s.has(t, http.StatusOK, "PR evidence")
	a.do(get("Mia", "/tasks/6/activity")).has(t, http.StatusOK, `href="/tasks?spec=PR+evidence"`)
	a.do(get("Mia", "/tasks/999")).has(t, http.StatusNotFound)
	a.do(get("", "/tasks/1")).has(t, http.StatusUnauthorized)
}
