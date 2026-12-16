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

// lastTasks lists the newest task of each saved task, the way the Tasks list does for a filter on one, with the
// result lines each task published.
type lastTasks struct {
	linkTasks
	bySpec map[domain.SpecName]domain.Task
	lines  map[domain.TaskID][]string
}

func (l lastTasks) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	t, ok := l.bySpec[f.Spec]
	if !ok || f.Limit != 1 {
		return domain.TaskList{}, nil
	}
	return domain.TaskList{Items: []domain.TaskListing{{Task: t, Page: len(l.lines[t.ID])}}, Total: 1}, nil
}

func (l lastTasks) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	out := make([]domain.ResultVersion, len(l.lines[id]))
	for i, line := range l.lines[id] {
		out[i] = domain.ResultVersion{Task: id, N: i + 1, Line: line}
	}
	return out, nil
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

func TestTheSavedTasksPageListsEachSavedTaskWithWhenItStartsAndItsLastTask(t *testing.T) {
	last := taskIn("142", domain.Done)
	last.Spec = &domain.Spec{Name: "Dependency check", File: "tasks/dependency-check.yaml"}
	last.CreatedAt = sunday.Add(-3 * time.Hour)
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	deps.Tasks = lastTasks{
		bySpec: map[domain.SpecName]domain.Task{"Dependency check": last},
		lines:  map[domain.TaskID][]string{"142": {"Older line.", "Upgraded 4 packages in one pull request."}},
	}

	code, body := pageAt(t, deps, "/task-specs")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body,
		">Saved tasks</h1>",
		`href="/task-specs/dependency-check"`, ">Dependency check</a>",
		"Every Monday at 06:00, Hong Kong time, one task per repository, or by hand · next 22:00 UTC · <span class=\"font-mono\">shop-web</span>",
		`href="/task-specs/pr-evidence"`, ">PR evidence</a>",
		"When a pull request is opened or updated on any repository the app is installed on, or by hand · <span class=\"font-mono\">any repository</span>")
	if strings.Contains(body, "example-org/shop-web<") {
		t.Errorf("the row names a repository by its whole path, not its short name")
	}
	hasAll(t, linkTo(t, body, "/tasks/142"), ">Done<", ">Upgraded 4 packages in one pull request.<", "3h ago")
	if n := strings.Count(body, `href="/tasks/`); n != 1 {
		t.Errorf("%d task links, want only the one saved task that has run", n)
	}
	if !strings.Contains(body, "No task yet") {
		t.Errorf("a saved task that never ran does not say so")
	}
}

func TestASavedTasksLastTaskSaysWhyItFailedOrWhatItAsks(t *testing.T) {
	failed := taskIn("150", domain.Failed)
	failed.Failure = "No tag after v2.3.0 to compare with.\ngit describe exited 128"
	asking := taskIn("151", domain.Waiting)
	deps := savedTaskDeps(dependencySpec, evidenceSpec)
	deps.Tasks = lastTasks{bySpec: map[domain.SpecName]domain.Task{"PR evidence": failed, "Dependency check": asking}}
	deps.Asks = &questions{list: []domain.Ask{
		{ID: 1, Task: "151", Kind: domain.AskQuestion, Text: "Upgrade", Answered: true},
		{ID: 2, Task: "151", Kind: domain.AskQuestion, Text: "Should a major version bump go in the same pull request? Two packages need one."},
	}}

	_, body := pageAt(t, deps, "/task-specs")
	hasAll(t, linkTo(t, body, "/tasks/150"), ">Failed<", ">No tag after v2.3.0 to compare with.<")
	hasAll(t, linkTo(t, body, "/tasks/151"), ">Should a major version bump go in the same pull request?<")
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
	hasAll(t, body, ">tasks/broken.yaml</a>", `title="line 3: on is not a map">line 3: on is not a map</span>`)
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
