package task_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const cannotRun = "acme/ui-kit is a submodule of acme/app, but the GitHub App is not installed on it. Install the App on it, or remove the submodule. A permissions line cannot help."

// admitting is a task service whose Admit refuses a task on app with cannotRun and asks about every other repository.
func admitting(h *harness, asked *[]domain.Repo) *task.Service {
	c := cfg
	c.Admit = func(_ context.Context, repo domain.Repo) error {
		*asked = append(*asked, repo)
		if repo == app {
			return &domain.StartRefusedError{Reason: cannotRun}
		}
		return nil
	}
	return task.New(h.mem, h.clock, c)
}

func refusedWith(t *testing.T, what string, err error) {
	t.Helper()
	var refused *domain.StartRefusedError
	if !errors.As(err, &refused) || refused.Reason != cannotRun || !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("%s: err = %v, want a refusal with %q", what, err, cannotRun)
	}
}

func TestAStartByHandOnARepositoryThatCannotRunIsRefusedAndMakesNoTask(t *testing.T) {
	h := newHarness(t)
	var asked []domain.Repo
	svc := admitting(h, &asked)
	_, err := svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: app, Prompt: "p", By: "ann"})
	refusedWith(t, "a start by hand", err)
	if n := len(h.mem.Tasks()); n != 0 || len(h.mem.Specs()) != 0 {
		t.Errorf("the refused start made %d tasks and %d spec writes", n, len(h.mem.Specs()))
	}
	h.ok(svc.StartByPerson(h.ctx(), task.StartInput{ID: "t2", Repo: blog, Prompt: "p", By: "ann"}))
	if len(asked) != 2 || asked[0] != app || asked[1] != blog {
		t.Errorf("Admit was asked about %v, want each start's repository", asked)
	}
}

func TestARetryOnARepositoryThatCannotRunIsRefusedAndMakesNoTask(t *testing.T) {
	h := newHarness(t)
	h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "old", Repo: app, Prompt: "p", By: "ann"}))
	h.slot("old")
	h.ok(h.report("old", task.Report{Kind: task.PartFailed}))
	var asked []domain.Repo
	_, err := admitting(h, &asked).Retry(h.ctx(), "again", "old", "ann")
	refusedWith(t, "a retry", err)
	if _, err := h.mem.Load(h.ctx(), "again"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the refused retry made task again: %v", err)
	}
}

func TestAnEventStartOnARepositoryThatCannotRunIsRefusedAndMakesNoTask(t *testing.T) {
	h := newHarness(t)
	var asked []domain.Repo
	_, err := admitting(h, &asked).StartByEvent(h.ctx(), h.evIn("e1", "acme/app#7", "abc"))
	refusedWith(t, "an event start", err)
	if n := len(h.mem.Tasks()); n != 0 {
		t.Errorf("the refused event start made %d tasks", n)
	}
}
