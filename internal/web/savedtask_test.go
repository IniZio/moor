package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type installed []domain.Repo

func (i installed) List(context.Context) domain.RepositoryList {
	return domain.RepositoryList{Repos: i}
}

func savedTaskDeps(files ...domain.SpecFile) Deps {
	return Deps{
		Tasks: linkTasks{}, Settings: linkSettings{}, Specs: homeSpecs{files}, Home: forgeHome{},
		Repos: installed{{Host: "github.com", Path: "example-org/shop-web"}},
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
		`<div class="phead rel"><h1>Dependency check</h1>`,
		`href="https://forge.example/example-org/team-home/blob/c0ffee1234/tasks/dependency-check.yaml"`,
		`>example-org/team-home/tasks/dependency-check.yaml</a>`,
		`<div class="box facts three">`, `>Starts</span>`,
		`On the schedule 0 6 * * 1 in Asia/Hong_Kong, one task per repository, or by hand`,
		`<b>Prompt</b>`, `<pre class="pad prompt">Read the dependency-audit skill first.`,
		`on {repository} &amp; say what needs a person.</pre>`,
		`href="/home/edit/tasks/dependency-check.yaml"`,
		`href="https://forge.example/example-org/team-home/commits/c0ffee1234/tasks/dependency-check.yaml"`, `>History</a>`)
	for _, banned := range []string{"self-check", "Skills it calls", "skills/dependency-audit"} {
		if strings.Contains(body, banned) {
			t.Errorf("the page shows %q", banned)
		}
	}

	_, body = pageAt(t, savedTaskDeps(dependencySpec, evidenceSpec), "/tasks?spec=PR+evidence")
	hasAll(t, body, `After the first result page, it asks for a self-check:`,
		`<pre class="pad prompt">Check your page against the evidence skill&#39;s check list.`)
}

func TestASavedTaskHasNoLinksWithoutAForge(t *testing.T) {
	bare := dependencySpec
	bare.Spec.Prompt = "Check the dependencies."
	deps := savedTaskDeps(bare)
	deps.Home = nil
	_, body := pageAt(t, deps, "/tasks?spec=Dependency+check")
	hasAll(t, body, `<span class="lnk mono">tasks/dependency-check.yaml</span>`)
	for _, banned := range []string{"History", "/home/edit/", "blob/"} {
		if strings.Contains(body, banned) {
			t.Errorf("a home with no forge page links %q", banned)
		}
	}
}

func TestEverySavedTaskCanBeRunByHand(t *testing.T) {
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	_, body := pageAt(t, deps, "/tasks?spec=Dependency+check")
	hasAll(t, body, `<details class="runmenu menu">`, `<summary class="btn primary">Run ▾</summary>`,
		`hx-post="/api/task-specs/Dependency%20check/run"`, `>Repository</label>`, `<option value="github.com/example-org/shop-web">`)
	_, body = pageAt(t, deps, "/tasks?spec=PR+evidence")
	hasAll(t, body, `<summary class="btn primary">Run ▾</summary>`, `>Pull request link</label>`, `hx-post="/api/task-specs/PR%20evidence/run"`)
}

func TestASavedTaskReadFromTheStoreEditsInThePortalAndLinksNoHomeFile(t *testing.T) {
	stored := dependencySpec
	stored.Version = 3
	_, body := pageAt(t, savedTaskDeps(stored), "/tasks?spec=Dependency+check")
	hasAll(t, body, `href="/task-specs/dependency-check"`, `<span class="lnk mono">tasks/dependency-check.yaml</span>`)
	for _, banned := range []string{"/home/edit/", "blob/", "commits/"} {
		if strings.Contains(body, banned) {
			t.Errorf("a saved task kept in the store links %q", banned)
		}
	}
}
