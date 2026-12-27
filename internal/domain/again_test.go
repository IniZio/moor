package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A retry of a thread's task is a thread's task: it owns no repository, holds what the thread held, and keeps the
// thread mark. Its access is a copy, so a change to one task's list is the other's no more.
func TestAThreadsTaskAgainIsAThreadsTask(t *testing.T) {
	t.Parallel()
	home := domain.Repo{Host: "github.com", Path: "acme/home"}
	web := domain.Repo{Host: "github.com", Path: "acme/shop-web"}
	was := domain.Task{
		ID: "1", Repo: home, Prompt: "Fix it", Ref: "main", State: domain.Done, StartedBy: "kai", OwnsNoRepo: true, InThread: true,
		Repos: []domain.TaskRepo{{Repo: home}, {Repo: web, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	}
	got := was.Again("2", "mia")
	want := domain.Task{
		ID: "2", Repo: home, Prompt: "Fix it", Ref: "main", State: domain.Queued, StartedBy: "mia", OwnsNoRepo: true, InThread: true,
		Repos: was.Repos, PersonWaits: domain.StartedFrom{By: "mia"}.PersonWaits(),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("again\n%+v\nwant\n%+v", got, want)
	}
	got.Repos[1].Actions = nil
	if len(was.Repos[1].Actions) != 1 {
		t.Error("the retry shares its access with the task it retries")
	}
}
