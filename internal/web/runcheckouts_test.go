package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// perRepoTask is a running task whose start record gives shop-web, handbook and api each a tree of their own.
func perRepoTask() domain.Task {
	t := taskIn("150", domain.Running)
	l := &domain.Lock{Layout: domain.LayoutPerRepo}
	for _, name := range []string{"shop-web", "handbook", "api"} {
		r := domain.Repo{Host: "github.com", Path: domain.RepoPath("example-org/" + name)}
		t.Repos = append(t.Repos, domain.TaskRepo{Repo: r, Actions: []domain.ForgeAction{domain.ForgeRead}})
		l.Repos = append(l.Repos, domain.LockRepo{Repo: r.String(), Tree: true})
	}
	t.Lock = l
	return t
}

func perRepoRows() []domain.EventRow {
	return (&script{id: "150"}).state(0, 0, domain.Queued, "started").
		state(sec(6), domain.Queued, domain.Starting, "slot taken on build-1").
		note(sec(11), domain.PhaseDesk, "build-1").
		note(sec(12), domain.PhasePrompt, "").
		state(sec(12), domain.Starting, domain.Running, "desk and proxy up").
		note(sec(20), domain.PhaseCheckout, "shop-web: main at 5f0e2b19c4d7").
		note(sec(21), domain.PhaseCheckout, "handbook: main at aaaaaaaaaaaa").
		note(sec(22), domain.PhaseCheckoutFailed, "api: fatal: unable to access the repository: 403").rows
}

func TestEachRepositorysCheckoutStepShowsItsOwnRefAndCommitAndAFailedOneItsReason(t *testing.T) {
	v := buildRun(perRepoTask(), perRepoRows(), start.Add(time.Minute))
	if v.Facts.Ref != "main" || v.Facts.Commit != "5f0e2b19c4d7" {
		t.Errorf("the facts say %q at %q, want the run repository's main at 5f0e2b19c4d7", v.Facts.Ref, v.Facts.Commit)
	}
	got := map[string]stepView{}
	for _, s := range partOf(t, v, partSetup).Steps {
		got[s.Name] = s
	}
	for name, want := range map[string]string{
		"Check out example-org/shop-web": "main|at 5f0e2b19c4d7",
		"Check out example-org/handbook": "main|at aaaaaaaaaaaa",
		"Check out example-org/api":      "fatal: unable to access the repository: 403",
	} {
		if s, ok := got[name]; !ok || strings.Join(s.Log, "|") != want {
			t.Errorf("step %q = %+v, want the log %q", name, s, want)
		}
	}
	if s := got["Check out example-org/api"]; s.Mark != domain.GroupFailed {
		t.Errorf("the failed checkout's step is marked %q, want failed", s.Mark)
	}
	if s := got["Check out example-org/handbook"]; s.Mark != domain.GroupDone {
		t.Errorf("handbook's step is marked %q, want done", s.Mark)
	}
}

func TestAFailedRunRepositoryCheckoutIsTheFactWithItsReason(t *testing.T) {
	rows := (&script{id: "150"}).state(0, 0, domain.Queued, "started").
		note(sec(20), domain.PhaseCheckoutFailed, "shop-web: fatal: 403").rows
	f := buildRun(perRepoTask(), rows, start.Add(time.Minute)).Facts
	if f.Failed != "fatal: 403" || f.Commit != "" {
		t.Errorf("the facts are %+v, want the checkout failed with git's reason", f)
	}
}

func TestTheRunAPIGivesEachRepositorysCheckout(t *testing.T) {
	got := map[string]jsonTaskRepo{}
	for _, r := range jsonRepositoriesOf(perRepoTask(), perRepoRows()) {
		got[r.Repository] = r
	}
	for repo, want := range map[string]jsonCheckout{
		"github.com/example-org/shop-web": {Ref: "main", Commit: "5f0e2b19c4d7"},
		"github.com/example-org/handbook": {Ref: "main", Commit: "aaaaaaaaaaaa"},
		"github.com/example-org/api":      {Failed: "fatal: unable to access the repository: 403"},
	} {
		if c := got[repo].Checkout; c == nil || *c != want {
			t.Errorf("%s checked out %+v, want %+v", repo, c, want)
		}
	}
}

func TestAPerRepositoryTaskWithNoTreeOfItsRunRepositorySaysNoneWasCheckedOut(t *testing.T) {
	task := perRepoTask()
	task.Lock.Repos[0].Tree = false
	rows := (&script{id: "150"}).state(0, 0, domain.Queued, "started").
		state(sec(12), domain.Starting, domain.Running, "desk and proxy up").rows
	var html strings.Builder
	if err := runBody(buildRun(task, rows, start.Add(time.Minute)), "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if got := html.String(); !strings.Contains(got, "None for this task") || strings.Contains(got, "Not yet") {
		t.Error("the checkout fact of a task with no tree of its run repository does not say none for this task")
	}
}
