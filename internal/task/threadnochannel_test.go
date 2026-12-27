package task_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// noChannelStart starts a thread on the home with the start input in, whose home settings give prompts write, and gives
// the task and the repositories whose settings were read for it.
func noChannelStart(t *testing.T, in task.StartInput) (domain.Task, []domain.Repo) {
	t.Helper()
	var read []domain.Repo
	c := cfg
	c.PromptForge = func(_ context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
		read = append(read, repo)
		return []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}, 3, nil
	}
	h := &harness{t: t, mem: tasktest.NewMemory(), clock: tasktest.NewClock(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))}
	h.svc = task.New(h.mem, h.clock, c)
	in.ID, in.Repo, in.By, in.Prompt, in.RepoDefault, in.InThread = "t1", orgHome, "kai", "Kai wrote: fix the login copy", true, true
	return h.ok(h.svc.StartByPerson(h.ctx(), in)).Task, read
}

// A start that says it owns no repository and lists none holds no access anywhere: the home's settings, which give prompts
// write here, are not read, and the person's words are followed by what the agent is told of the channel.
func TestAThreadWithNoRepositoryToReachHoldsNoAccessAndReadsNoSettings(t *testing.T) {
	t.Parallel()
	got, read := noChannelStart(t, task.StartInput{OwnsNoRepo: true, Known: []domain.Repo{shopWeb, shopAPI}})
	if !got.OwnsNoRepo || got.Repo != orgHome || !reflect.DeepEqual(got.Repos, []domain.TaskRepo{{Repo: orgHome}}) {
		t.Errorf("task on %v owning none %v holds %+v, want the home with no access", got.Repo, got.OwnsNoRepo, got.Repos)
	}
	if len(read) != 0 {
		t.Errorf("settings read of %v, want none", read)
	}
	want := "Kai wrote: fix the login copy\n\n" + domain.NoChannelText([]domain.Repo{shopWeb, shopAPI})
	if got.Prompt != want {
		t.Errorf("prompt\n%s\nwant\n%s", got.Prompt, want)
	}
}

// The fact is the start's own: a list of repositories alone makes no thread, and a thread that lists some is still one.
func TestOnlyTheStartsOwnFactMakesAThreadAndTheListIsOnlyGrants(t *testing.T) {
	t.Parallel()
	listed, _ := noChannelStart(t, task.StartInput{Among: []domain.Repo{shopWeb}})
	if listed.OwnsNoRepo {
		t.Errorf("a start that only lists a repository owns none")
	}
	both, _ := noChannelStart(t, task.StartInput{OwnsNoRepo: true, Among: []domain.Repo{shopWeb}})
	if !both.OwnsNoRepo || both.Repos[len(both.Repos)-1].Repo != shopWeb {
		t.Errorf("a thread among shop-web owns none %v and holds %+v", both.OwnsNoRepo, both.Repos)
	}
}
