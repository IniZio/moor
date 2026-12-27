package domain_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	threadHome = domain.Repo{Host: "github.com", Path: "oursky/home"}
	threadWeb  = domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	threadAPI  = domain.Repo{Host: "github.com", Path: "oursky/shop-api"}
)

// A thread's task takes on each repository what its settings give prompts there, named for that repository: read when
// they set none, their "." grants with their push rules when they set some, and nothing when they give none.
func TestAThreadTakesOnEachRepositoryWhatItsSettingsGivePrompts(t *testing.T) {
	t.Parallel()
	read := []domain.ForgeAction{domain.ForgeRead}
	rule := []domain.PushRule{{Branches: []string{"fix"}}}
	cases := map[string]struct {
		prompts []domain.ForgeGrant
		want    []domain.ForgeGrant
	}{
		"none set":     {nil, []domain.ForgeGrant{{Repo: threadWeb, Actions: read}}},
		"given none":   {[]domain.ForgeGrant{{Here: true}}, nil},
		"read":         {[]domain.ForgeGrant{{Here: true, Actions: read}}, []domain.ForgeGrant{{Repo: threadWeb, Actions: read}}},
		"a push rule":  {[]domain.ForgeGrant{{Here: true, Actions: read, Pushes: rule}}, []domain.ForgeGrant{{Repo: threadWeb, Actions: read, Pushes: rule}}},
		"another repo": {[]domain.ForgeGrant{{Repo: threadAPI, Actions: read}}, nil},
	}
	for name, c := range cases {
		if got := domain.AmongGrants(threadWeb, c.prompts); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestAThreadIsToldEachRepositoryWithItsAccessInAWordAndHowToBegin(t *testing.T) {
	t.Parallel()
	got := domain.AmongText([]domain.StartAccess{
		{Repo: threadWeb, Actions: []domain.ForgeAction{domain.ForgeRead}},
		{Repo: threadAPI},
	})
	want := "This thread has no repository of its own. The channel names these, each with the access you start with:\n" +
		"- github.com/oursky/shop-web: read\n" +
		"- github.com/oursky/shop-api: none\n" +
		"You have no checkout yet. Call forge_clone with the repository the work needs. Its answer says where the checkout is.\n" +
		"If it is unclear which, ask the person in this thread in words.\n" +
		"To link a repository moor knows to this channel, call propose with why and repository alone. A person applies the link in this thread."
	if got != want {
		t.Errorf("told\n%s\nwant\n%s", got, want)
	}
	if push := domain.AmongText([]domain.StartAccess{{Repo: threadWeb, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}); !strings.Contains(push, "shop-web: write\n") {
		t.Errorf("read and push told as %q, want write", push)
	}
}

func TestAThreadIsToldFortyRepositoriesAndHowManyMore(t *testing.T) {
	t.Parallel()
	many := make([]domain.StartAccess, 43)
	for i := range many {
		many[i] = domain.StartAccess{Repo: domain.Repo{Host: "github.com", Path: domain.RepoPath(fmt.Sprintf("oursky/r%d", i))}}
	}
	got := domain.AmongText(many)
	if !strings.Contains(got, "- github.com/oursky/r39: none\n- and 3 more\n") || strings.Contains(got, "r40") {
		t.Errorf("told %q, want forty repositories and then and 3 more", got)
	}
}

// SettingsRepo answers from the fact the thread's start stored, and from nothing else: a thread has none even with read on
// the home, and a person's task on the home with no access there has the home's, as a task on another repository has its own.
func TestSettingsRepoAnswersFromTheStoredFactAlone(t *testing.T) {
	t.Parallel()
	read := []domain.ForgeAction{domain.ForgeRead}
	thread := domain.Task{Repo: threadHome, OwnsNoRepo: true, Repos: []domain.TaskRepo{{Repo: threadHome, Actions: read}, {Repo: threadWeb, Actions: read}}}
	bare := domain.Task{Repo: threadHome, Repos: []domain.TaskRepo{{Repo: threadHome}}}
	other := domain.Task{Repo: threadWeb, Repos: []domain.TaskRepo{{Repo: threadWeb}}}
	cases := map[string]struct {
		task domain.Task
		want domain.Repo
	}{
		"a thread with read on the home":         {thread, domain.Repo{}},
		"a person's task on the home, no access": {bare, threadHome},
		"a task on another repository":           {other, threadWeb},
	}
	for name, c := range cases {
		got, ok := c.task.SettingsRepo().Repo()
		if got != c.want || ok != c.want.Complete() {
			t.Errorf("%s: %v %v, want %v", name, got, ok, c.want)
		}
	}
}
