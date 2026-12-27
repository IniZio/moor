package task_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

var (
	orgHome  = domain.Repo{Host: "github.com", Path: "acme/home"}
	shopWeb  = domain.Repo{Host: "github.com", Path: "acme/shop-web"}
	shopAPI  = domain.Repo{Host: "github.com", Path: "acme/shop-api"}
	readOnly = []domain.ForgeAction{domain.ForgeRead}
)

// threadStart starts a thread's task on the home among shop-web, whose settings set nothing for prompts, and shop-api,
// whose settings give prompts none, and gives the task and each repository Admit was asked of.
func threadStart(t *testing.T) (domain.Task, []domain.Repo) {
	t.Helper()
	var admitted []domain.Repo
	c := cfg
	c.PromptForge = func(_ context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
		if repo == shopAPI {
			return []domain.ForgeGrant{{Here: true}}, 4, nil
		}
		return nil, 0, nil
	}
	c.Admit = func(_ context.Context, repo domain.Repo) error {
		admitted = append(admitted, repo)
		return nil
	}
	mem := tasktest.NewMemory()
	h := &harness{t: t, mem: mem, clock: tasktest.NewClock(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))}
	h.svc = task.New(mem, h.clock, c)
	out := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: orgHome, Prompt: "Kai wrote: fix the login copy", By: "kai", RepoDefault: true, OwnsNoRepo: true, Among: []domain.Repo{shopWeb, shopAPI}}))
	return out.Task, admitted
}

// A thread's task holds nothing on the home and on each repository of the channel what a start there would hold: read
// on shop-web, nothing on shop-api. Admit reads the home alone, as for any task on the home.
func TestAThreadsTaskHoldsWhatEachChannelRepositoryGivesPromptsAndNothingOnTheHome(t *testing.T) {
	t.Parallel()
	got, admitted := threadStart(t)
	want := []domain.TaskRepo{{Repo: orgHome}, {Repo: shopWeb, Actions: readOnly}}
	if !reflect.DeepEqual(got.Repos, want) || got.Repo != orgHome {
		t.Errorf("task on %v holds %+v, want the home with %+v", got.Repo, got.Repos, want)
	}
	if !reflect.DeepEqual(admitted, []domain.Repo{orgHome}) {
		t.Errorf("admit asked of %v, want the home alone", admitted)
	}
}

func TestAThreadsTaskIsToldTheChannelsRepositoriesAfterThePersonsWords(t *testing.T) {
	t.Parallel()
	got, _ := threadStart(t)
	want := "Kai wrote: fix the login copy\n\n" + domain.AmongText([]domain.StartAccess{{Repo: shopWeb, Actions: readOnly}, {Repo: shopAPI}})
	if got.Prompt != want || !strings.Contains(got.Prompt, "acme/shop-api: none") {
		t.Errorf("prompt\n%s\nwant\n%s", got.Prompt, want)
	}
}
