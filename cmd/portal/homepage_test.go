package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestHomeIsTheBoxFirstPageWithTheGreetingTheMoorhenAndNoRedirect(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	r := a.do(get("Mia", "/"))
	r.has(t, http.StatusOK,
		`<h1 class="mo-greeting">Hi Mia, what should the agent take on?</h1>`,
		`id="home-mark"`, `data-pose="rest"`, `data-spare`, `<script src="/static/home.js" defer>`,
		`data-variant="hero"`, `name="hero" value="1"`, `name="repository" value="github.com/example-org/shop-web"`,
		`aria-label="Start task"`, `data-round`, `aria-label="What should the agent do?"`,
		`href="/" aria-current="page" aria-describedby="rail-tip-home"`)
	r.lacks(t, `mo-composer`, `>Start</button>`, `id="filters"`, `id="rows"`)
	if r.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("/ Cache-Control = %q, want no-cache", r.header.Get("Cache-Control"))
	}
}

func TestHomeOffersTheExamplesAndThePromiseToAPersonWithNoTask(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	a.do(get("Mia", "/")).has(t, http.StatusOK, `id="ideas"`, `Explain how sign-in works in this repository`, `a fresh sandbox with the repository checked out`)
}

func TestHomeExplainsWhenSettingsAllowNoRepository(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	r := a.do(get("Mia", "/"))
	r.has(t, http.StatusOK, "GitHub is not connected yet. Add the GitHub App in ", `<a href="/settings/connections">Connections</a>`, " to pick a repository.")
	r.lacks(t, `id="ideas"`)
}

func TestHomeShortcutsAreSavedTasksAndTheNewestResultPages(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	seedProduced(a)
	r := a.do(get("Mia", "/"))
	r.has(t, http.StatusOK, `aria-label="Start from a saved task or a recent result"`,
		`href="/task-specs/`, `saved task · `, `href="/tasks/4/result"`, `href="/tasks/1/result"`, `result page · `, `Browse saved tasks`, `href="/task-specs"`)
	r.lacks(t, `href="/tasks/2/result"`, `href="/tasks/3/result"`, `href="/tasks/5/result"`, `id="ideas"`, `broken.yaml`)
	if strings.Index(r.body, `href="/tasks/4/result"`) > strings.Index(r.body, `href="/tasks/1/result"`) {
		t.Error("the newest result page is not first")
	}
}

func TestHomeListsTheWorkingTasksOnceWithTheirCount(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	a.seed(seeded("1", 1, domain.Running, "Mia"), seeded("2", 2, domain.Running, "Mia"), seeded("3", 3, domain.Done, "Mia"))
	r := a.do(get("Mia", "/"))
	r.has(t, http.StatusOK, `id="now-working"`, `class="os-group-header-name">Working</span><span class="os-group-header-count">2</span>`, `href="/tasks/2"`, `data-state="working"`)
	r.lacks(t, `id="now-needs"`, "need you", "2 working", `href="/tasks/3"`)
}

func TestHomeNamesNoTasksThatNeedThePersonWhenNothingWaits(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.do(get("Mia", "/")).lacks(t, "need you", "needs you")
}

func TestTheBoxKeepsItsHeroFormWhenAPickOrAStartAnswersIt(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	pick := a.do(hx(get("Mia", "/api/repositories/pick?hero=1&repository=github.com/example-org/shop-web")))
	pick.has(t, http.StatusOK, `name="hero" value="1"`, `data-round`, `aria-label="Start task"`)
	started := a.do(hx(req{method: http.MethodPost, path: "/api/tasks", person: "Mia", form: url.Values{"repository": {"example-org/shop-web"}, "prompt": {"Add a coupon"}, "hero": {"1"}}}))
	started.has(t, http.StatusOK)
	started.lacks(t, "Started task")
	if got := started.header.Get("HX-Redirect"); got != "/tasks/1" {
		t.Errorf("HX-Redirect = %q, want /tasks/1", got)
	}
	if started.header.Get("HX-Trigger") != "" {
		t.Errorf("a Home start redirects and sends no trigger: %q", started.header.Get("HX-Trigger"))
	}
	refused := a.do(hx(req{method: http.MethodPost, path: "/api/tasks", person: "Mia", form: url.Values{"repository": {"example-org/shop-web"}, "prompt": {"  "}, "hero": {"1"}}}))
	if refused.header.Get("HX-Redirect") != "" {
		t.Error("a refused Home start must stay on Home")
	}
	plain := a.do(hx(startForm("Mia", "example-org/shop-web", "Add a coupon")))
	plain.has(t, http.StatusOK, `class="os-composer" data-variant="inline"`, `>Start</button>`)
	plain.lacks(t, `data-variant="hero"`, `name="hero"`)
}
