package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type installed []domain.Repo

func (i installed) List(context.Context) domain.RepositoryList {
	return domain.RepositoryList{Repos: i}
}

// sunday is the portal's clock in the saved task tests, Sunday 6 December 2026 at 11:40 UTC.
var sunday = time.Date(2026, time.December, 6, 11, 40, 0, 0, time.UTC)

// schedules words the one cron the saved task tests use and starts it at next, so the page's wording and its clock
// are what the tests read.
type schedules struct{ next time.Time }

func (schedules) Words(s domain.ScheduleOn) (string, bool) {
	if s.Cron == "0 6 * * 1" && s.Timezone == "Asia/Hong_Kong" {
		return "Every Monday at 06:00, Hong Kong time", true
	}
	return "", false
}

func (c schedules) Next(domain.ScheduleOn, time.Time) (time.Time, bool) {
	return c.next, !c.next.IsZero()
}

func savedTaskDeps(files ...domain.SpecFile) Deps {
	return Deps{
		Tasks: linkTasks{}, Settings: linkSettings{}, Specs: homeSpecs{files}, Home: forgeHome{},
		Repos:     installed{{Host: "github.com", Path: "example-org/shop-web"}},
		Schedules: schedules{next: time.Date(2026, time.December, 6, 22, 0, 0, 0, time.UTC)},
		Now:       func() time.Time { return sunday },
	}
}

var dependencySpec = domain.SpecFile{
	File: "tasks/dependency-check.yaml", Commit: "c0ffee1234",
	Spec: domain.TaskSpec{
		Name:         "Dependency check",
		Repositories: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}},
		On:           domain.On{Schedule: []domain.ScheduleOn{{Cron: "0 6 * * 1", Timezone: "Asia/Hong_Kong"}}},
		Prompt:       "Read the dependency-audit skill first.\nList the open alerts on {repository} & say what needs a person.",
	},
}

var evidenceSpec = domain.SpecFile{
	File: "tasks/pr-evidence.yaml", Commit: "c0ffee1234",
	Spec: domain.TaskSpec{
		Name:         "PR evidence",
		On:           domain.On{PullRequest: &domain.PullRequestOn{}},
		Prompt:       "Read the evidence skill first.\nShow evidence for the pull request.",
		ReviewPrompt: "Check your page against the evidence skill's check list.\nFix what fails, then publish again.",
	},
}

func TestASavedTaskPageShowsItsPromptAndWhenItStartsAndGuessesNoSkills(t *testing.T) {
	code, body := pageAt(t, savedTaskDeps(dependencySpec, evidenceSpec), "/tasks?spec=Dependency+check")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body,
		`>Dependency check</h1>`,
		`>tasks/dependency-check.yaml</p>`,
		`>Starts</span>`,
		`Every Monday at 06:00, Hong Kong time, one task per repository, or by hand`,
		`>Next</span><span>Mon 7 Dec 06:00 HKT</span>`,
		`<b>Prompt</b>`, `>Read the dependency-audit skill first.`,
		`on {repository} &amp; say what needs a person.</pre>`,
		`href="/task-specs/dependency-check"`)
	if strings.Contains(body, "on the schedule") || strings.Contains(body, "0 6 * * 1") {
		t.Errorf("the page shows the cron as written")
	}
	for _, banned := range []string{"self-check", "Skills it calls", "skills/dependency-audit"} {
		if strings.Contains(body, banned) {
			t.Errorf("the page shows %q", banned)
		}
	}

	_, body = pageAt(t, savedTaskDeps(dependencySpec, evidenceSpec), "/tasks?spec=PR+evidence")
	hasAll(t, body, `After the first result page, it asks for a self-check:`,
		`>Check your page against the evidence skill&#39;s check list.`)
}

// A next start on a later day names the day, as the other times of the portal do, and a pull request task has none.
func TestASavedTaskPageNamesTheDayOfANextStartAndHasNoneForAPullRequestTask(t *testing.T) {
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	deps.Schedules = schedules{next: time.Date(2026, time.December, 7, 22, 0, 0, 0, time.UTC)}
	_, body := pageAt(t, deps, "/tasks?spec=Dependency+check")
	hasAll(t, body, `>Next</span><span>Tue 8 Dec 06:00 HKT</span>`)
	_, body = pageAt(t, deps, "/tasks?spec=PR+evidence")
	if strings.Contains(body, ">Next</span>") {
		t.Errorf("a pull request task shows a next start")
	}
}

// A schedule the words do not cover keeps its cron text, so the page never hides when a task starts.
func TestASavedTaskPageKeepsTheCronOfAScheduleThatHasNoWords(t *testing.T) {
	odd := dependencySpec
	odd.Spec.On = domain.On{Schedule: []domain.ScheduleOn{{Cron: "0 9 1 * *"}}}
	_, body := pageAt(t, savedTaskDeps(odd), "/tasks?spec=Dependency+check")
	hasAll(t, body, `On the schedule 0 9 1 * *, one task per repository, or by hand`)
}

func TestASavedTaskHasNoLinksWithoutAForge(t *testing.T) {
	bare := dependencySpec
	bare.Spec.Prompt = "Check the dependencies."
	deps := savedTaskDeps(bare)
	deps.Home = nil
	_, body := pageAt(t, deps, "/tasks?spec=Dependency+check")
	hasAll(t, body, `>tasks/dependency-check.yaml</p>`)
	for _, banned := range []string{"History", "/home/edit/", "blob/"} {
		if strings.Contains(body, banned) {
			t.Errorf("a home with no forge page links %q", banned)
		}
	}
}

func TestEverySavedTaskCanBeRunByHand(t *testing.T) {
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	_, body := pageAt(t, deps, "/tasks?spec=Dependency+check")
	hasAll(t, body, `>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`,
		`hx-post="/api/task-specs/Dependency%20check/run"`, `>Repository</label>`, `id="rpick"`, `name="repository" value="github.com/example-org/shop-web"`, `name="spec" value="Dependency check"`)
	_, body = pageAt(t, deps, "/tasks?spec=PR+evidence")
	hasAll(t, body, `>Run<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, `>Pull request link</label>`, `hx-post="/api/task-specs/PR%20evidence/run"`)
}

func TestASavedTaskReadFromTheStoreEditsInThePortalAndLinksNoHomeFile(t *testing.T) {
	stored := dependencySpec
	stored.Version = 3
	_, body := pageAt(t, savedTaskDeps(stored), "/tasks?spec=Dependency+check")
	hasAll(t, body, `href="/task-specs/dependency-check"`, `>tasks/dependency-check.yaml</p>`)
	for _, banned := range []string{"/home/edit/", "blob/", "commits/"} {
		if strings.Contains(body, banned) {
			t.Errorf("a saved task kept in the store links %q", banned)
		}
	}
}

// The Run menu's search lists what that Run offers: every repository for a saved task that names none, only its own
// for one that does.
func TestTheRunMenuSearchesTheRepositoriesTheSavedTaskOffers(t *testing.T) {
	deps := savedTaskDeps(dependencySpec, anywhereSpec)
	deps.Repos = installed{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "github.com", Path: "example-org/docs-site"}}
	_, body := pageAt(t, deps, "/api/repositories/pick/list?q=docs&spec=Anywhere")
	hasAll(t, body, "example-org/docs-site")
	_, body = pageAt(t, deps, "/api/repositories/pick/list?q=docs&spec=Dependency+check")
	hasAll(t, body, "No repository matches.")
	if strings.Contains(body, "docs-site") {
		t.Errorf("a saved task with its own repositories offers another: %s", body)
	}
	_, body = pageAt(t, deps, "/api/repositories/pick/list?q=docs")
	hasAll(t, body, "example-org/docs-site")
	_, body = pageAt(t, deps, "/api/repositories/pick?open=1&spec=Anywhere")
	hasAll(t, body, `name="spec" value="Anywhere"`, `hx-include="#rpick [type=hidden]"`)
}

func TestTheRepositoryMenuSearchesFromEightRepositoriesUp(t *testing.T) {
	deps := savedTaskDeps(anywhereSpec)
	for _, n := range []int{1, 7, 8, 65} {
		var repos installed
		for i := range n {
			repos = append(repos, domain.Repo{Host: "github.com", Path: domain.RepoPath(fmt.Sprintf("example-org/svc-%02d", i))})
		}
		deps.Repos = repos
		_, body := pageAt(t, deps, "/api/repositories/pick?open=1")
		searches := strings.Contains(body, `aria-label="Search repositories"`)
		if searches != (n >= 8) {
			t.Errorf("with %d repositories the menu has a search field: %v", n, searches)
		}
		if n >= 8 && !strings.Contains(body, fmt.Sprintf(`placeholder="Search %d repositories"`, n)) {
			t.Errorf("with %d repositories the search does not say how many it holds: %s", n, body)
		}
	}
}

// A repository named twice, by the App's list or by a saved task, is one row, and a read-only one keeps its flag.
func TestTheRepositoryMenuListsARepositoryOnceWhateverNamesItTwice(t *testing.T) {
	web := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	api := domain.Repo{Host: "github.com", Path: "example-org/shop-api"}
	s := &server{deps: Deps{Repos: installed{web, api, web, api}, Now: func() time.Time { return sunday }}}
	reach := domain.Reach{Repos: []domain.RepoAccess{{Repo: web, Push: true}, {Repo: api}}, FetchedAt: sunday}
	m := s.repoMenuOf(withSight(domain.SightOf(reach, "GitHub", sunday)))
	if !slices.Equal(m.Seen, []domain.Repo{web, api}) || !slices.Equal(m.Repos, []domain.Repo{web}) {
		t.Fatalf("the menu sees %v and starts on %v", m.Seen, m.Repos)
	}
	rows := renderText(t, repoRows(m, ""))
	if strings.Count(rows, "example-org/shop-api<") != 1 || strings.Count(rows, ">read only<") != 1 {
		t.Errorf("the twice-listed read-only repository is not one flagged row: %s", rows)
	}
	run := repoMenu{Repos: []domain.Repo{web, api}}.forRun(specEntry{Name: "twice", Spec: domain.TaskSpec{Repositories: []domain.Repo{api, web, api}}})
	if !slices.Equal(run.Seen, []domain.Repo{api, web}) {
		t.Errorf("a saved task naming a repository twice offers %v", run.Seen)
	}
}

var anywhereSpec = domain.SpecFile{
	File: "tasks/anywhere.yaml", Commit: "c0ffee1234",
	Spec: domain.TaskSpec{Name: "Anywhere", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "Look around."},
}
