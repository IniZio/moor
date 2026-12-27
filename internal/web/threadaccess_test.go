package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A thread's task, born on the home with nothing there, shows no repository of its own on its page and in task_read,
// and each repository it holds access on with that access. A task on the home that reads it shows its access as before.
func TestAThreadsTaskShowsNoRepositoryOfItsOwnAndTheAccessItHoldsOnEachRepository(t *testing.T) {
	t.Parallel()
	home := domain.Repo{Host: "github.com", Path: "example-org/team-home"}
	web := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	api := domain.Repo{Host: "github.com", Path: "example-org/shop-api"}
	read := []domain.ForgeAction{domain.ForgeRead}
	thread := domain.Task{ID: "9", Repo: home, Prompt: "Look around", StartedBy: "Kai", State: domain.Running, Repos: []domain.TaskRepo{
		{Repo: home}, {Repo: web, Actions: read}, {Repo: api, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
	}}
	want := "no repository of its own · example-org/shop-web: read · example-org/shop-api: read, push"
	if got := taskAccessOf(thread, nil, home).Line(); got != want {
		t.Errorf("thread access %q, want %q", got, want)
	}
	if got := buildRunWith(thread, nil, time.Now(), runLinks{home: home}).Access.Line(); got != want {
		t.Errorf("thread page access %q, want %q", got, want)
	}
	onHome := domain.Task{ID: "10", Repo: home, Prompt: "Tidy", StartedBy: "Kai", State: domain.Running, Repos: []domain.TaskRepo{{Repo: home, Actions: read}}}
	if got, was := taskAccessOf(onHome, nil, home).Line(), startAccessOf(domain.StartAccessOf(onHome, nil)).Line(); got != was {
		t.Errorf("a task on the home shows %q, want %q as before", got, was)
	}
}
