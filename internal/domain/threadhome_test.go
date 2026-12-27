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
		"If it is unclear which, ask the person in this thread in words."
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

// Only a plain prompt on the home that holds nothing there owns no repository: a task on the home with read there, a
// saved task's run on the home and a task on another repository each own theirs.
func TestOnlyAPlainPromptOnTheHomeThatHoldsNothingThereOwnsNoRepository(t *testing.T) {
	t.Parallel()
	thread := domain.Task{Repo: threadHome, Repos: []domain.TaskRepo{{Repo: threadHome}, {Repo: threadWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	reads := domain.Task{Repo: threadHome, Repos: []domain.TaskRepo{{Repo: threadHome, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	saved := thread
	saved.Spec, saved.Event = &domain.Spec{Name: "evidence"}, &domain.Event{Source: "github"}
	other := domain.Task{Repo: threadWeb, Repos: []domain.TaskRepo{{Repo: threadWeb}}}
	cases := map[string]struct {
		task domain.Task
		home domain.Repo
		want bool
	}{
		"a thread's task":    {thread, threadHome, true},
		"no home":            {thread, domain.Repo{}, false},
		"read on the home":   {reads, threadHome, false},
		"a saved task's run": {saved, threadHome, false},
		"another repository": {other, threadHome, false},
	}
	for name, c := range cases {
		if got := c.task.OwnsNoRepo(c.home); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
