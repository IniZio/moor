package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// lastTasks lists the newest task of every saved task in one read, as the store does for LatestOfSpec, and counts the
// reads, so a page that reads once for each saved task is caught.
type lastTasks struct {
	linkTasks
	bySpec map[domain.SpecName]domain.TaskListing
	reads  *int
}

func (l lastTasks) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	if !f.LatestOfSpec {
		return domain.TaskList{}, nil
	}
	*l.reads++
	var items []domain.TaskListing
	for _, it := range l.bySpec {
		items = append(items, it)
	}
	return domain.TaskList{Items: items, Total: len(items)}, nil
}

// linkTo is the markup of the first link to href, from its opening tag to its end.
func linkTo(t *testing.T, body, href string) string {
	t.Helper()
	at := strings.Index(body, `href="`+href+`"`)
	if at < 0 {
		t.Fatalf("no link to %s", href)
	}
	end := strings.Index(body[at:], "</a>")
	return body[at : at+end]
}

func TestTheSavedTasksPageListsEachSavedTaskOnOneLineWithItsLastRunFromOneRead(t *testing.T) {
	last := taskIn("142", domain.Done)
	last.Spec = &domain.Spec{Name: "Dependency check", File: "tasks/dependency-check.yaml"}
	last.CreatedAt = sunday.Add(-3 * time.Hour)
	dep := dependencySpec
	dep.Version = 7
	deps := savedTaskDeps(dep, evidenceSpec)
	reads := 0
	deps.Tasks = lastTasks{reads: &reads, bySpec: map[domain.SpecName]domain.TaskListing{
		"Dependency check": {Task: last, Result: domain.ResultGist{Line: "Upgraded 4 packages.", Counts: "1 Blocked · 4 Upgraded", Worst: domain.OutcomeBlocked}},
	}}

	code, body := pageAt(t, deps, "/task-specs")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body,
		">Saved tasks</h1>", "2 saved tasks · 1 ran today",
		`href="/saved/dependency-check"`, ">Dependency check</span>", ">v7</span>",
		"Mon 06:00", `<span class="mo-mono">shop-web</span>`, "Mon 7 Dec 06:00 HKT",
		`href="/saved/pr-evidence"`, ">PR evidence</span>", "pull requests", `<span class="mo-sv-plain">every repository</span>`,
		"Never ran", `href="/saved/dependency-check?run=1"`)
	if strings.Contains(body, "example-org/shop-web<") {
		t.Errorf("the row names a repository by its whole path, not its short name")
	}
	hasAll(t, linkTo(t, body, "/tasks/142"), `aria-label="Blocked"`, `data-tone="wait">1 Blocked · 4 Upgraded<`)
	if !strings.Contains(body, ">3h<") {
		t.Errorf("the row does not give the age of the last run")
	}
	if n := strings.Count(body, `href="/tasks/`); n != 1 {
		t.Errorf("%d task links, want only the one saved task that has run", n)
	}
	if reads != 1 {
		t.Errorf("%d reads of the last runs, want one for all saved tasks", reads)
	}
}

func TestASavedTasksLastRunSaysWhyItFailedOrWhatItAsks(t *testing.T) {
	failed := taskIn("150", domain.Failed)
	failed.Spec = &domain.Spec{Name: "PR evidence"}
	failed.Failure = "No tag after v2.3.0 to compare with.\ngit describe exited 128"
	asking := taskIn("151", domain.Waiting)
	asking.Spec = &domain.Spec{Name: "Dependency check"}
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	reads := 0
	deps.Tasks = lastTasks{reads: &reads, bySpec: map[domain.SpecName]domain.TaskListing{
		"PR evidence": {Task: failed}, "Dependency check": {Task: asking},
	}}
	deps.Asks = &questions{list: []domain.Ask{
		{ID: 1, Task: "151", Kind: domain.AskQuestion, Text: "Upgrade", Answered: true},
		{ID: 2, Task: "151", Kind: domain.AskQuestion, Text: "Should a major version bump go in the same pull request? Two packages need one."},
	}}

	_, body := pageAt(t, deps, "/task-specs")
	hasAll(t, linkTo(t, body, "/tasks/150"), `aria-label="Failed"`, ">No tag after v2.3.0 to compare with.<")
	hasAll(t, linkTo(t, body, "/tasks/151"), `aria-label="Needs you"`, `data-tone="wait">Should a major version bump go in the same pull request?<`)
	if strings.Contains(body, "git describe exited") || strings.Contains(body, "Two packages need one.") {
		t.Errorf("the row shows more than the reason's or the question's first line")
	}
}

func TestTheSavedTasksPageExplainsASavedTaskWhenThereAreNone(t *testing.T) {
	code, body := pageAt(t, savedTaskDeps(), "/task-specs")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, "a stored prompt with its triggers and access, which people start again and again")
	if strings.Contains(body, "task spec") {
		t.Errorf("the page says task spec, not saved task")
	}
}

func TestTheSavedTasksPageShowsAFileThatHoldsNoSavedTaskWithItsProblem(t *testing.T) {
	broken := domain.SpecFile{File: "tasks/broken.yaml", Problem: "line 3: on is not a map"}
	_, body := pageAt(t, savedTaskDeps(broken), "/task-specs")
	hasAll(t, body, ">tasks/broken.yaml</span>", `title="line 3: on is not a map">line 3: on is not a map</span>`)
}

func TestTheRailLinksSavedTasksAfterInboxAndMarksItOnItsPages(t *testing.T) {
	_, body := pageAt(t, savedTaskDeps(dependencySpec), "/task-specs")
	tasks, inbox, saved := strings.Index(body, `href="/tasks" `), strings.Index(body, `href="/inbox" `), strings.Index(body, `href="/task-specs" `)
	if tasks < 0 || inbox <= tasks || saved <= inbox {
		t.Fatalf("the rail does not list Tasks, Inbox, Saved tasks in that order (%d %d %d)", tasks, inbox, saved)
	}
	hasAll(t, body, `href="/task-specs" aria-current="page"`)
	if n := len(regexp.MustCompile(`href="[^"]*" aria-current="page"`).FindAllString(body, -1)); n != 1 {
		t.Errorf("%d links are current, want 1", n)
	}

	page := call(taskSpecReplica(newTable(), "mia"), http.MethodGet, "/task-specs/never-saved", nil).Body.String()
	hasAll(t, page, `href="/task-specs" aria-current="page"`)
	_, body = pageAt(t, savedTaskDeps(dependencySpec), "/tasks")
	hasAll(t, body, `href="/tasks" aria-current="page"`)
	if strings.Contains(body, `href="/task-specs" aria-current`) {
		t.Errorf("Saved tasks is marked current on the Tasks page")
	}
}

func TestTheSavedTasksPageSaysOnceThatTheAppIsInstalledNowhereAndDrawsNoWarningOnRows(t *testing.T) {
	deps := savedTaskDeps(dependencySpec)
	deps.Repos = installed{}
	_, body := pageAt(t, deps, "/task-specs")
	hasAll(t, body, `class="mo-sv-install"`, domain.NoInstallation)
	if n := strings.Count(body, domain.NoInstallation); n != 1 {
		t.Errorf("the notice appears %d times, want once", n)
	}
	if strings.Contains(body, "mo-sv-warn") {
		t.Errorf("a row draws a warning although the notice already says it")
	}
}

func TestTheSavedTasksPageWarnsOnlyOnRowsWhoseRepositoryIsMissingWhenSomeAreInstalled(t *testing.T) {
	missing := dependencySpec
	missing.File = "tasks/other.yaml"
	missing.Spec.Name = "Other"
	missing.Spec.Repositories = []domain.Repo{{Host: "github.com", Path: "example-org/gone"}}
	_, body := pageAt(t, savedTaskDeps(dependencySpec, missing), "/task-specs")
	if strings.Contains(body, domain.NoInstallation) || strings.Contains(body, "mo-sv-install") {
		t.Errorf("the page says the app is installed nowhere, but it is installed on one")
	}
	if n := strings.Count(body, "mo-sv-warn"); n != 1 {
		t.Errorf("%d warnings, want one on the row whose repository is missing", n)
	}
	hasAll(t, body, "example-org/gone is not a repository the app is installed on")
}
