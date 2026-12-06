package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnAccessChangeIsWhatTheNewGrantsWriteAndItsLinesSayEachMove(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs-site"}
	wiki := domain.Repo{Host: "git.example.org", Path: "team/wiki"}
	read, push := domain.ForgeRead, domain.ForgePush
	task := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop, Actions: []domain.ForgeAction{read, push}}, {Repo: wiki, Actions: []domain.ForgeAction{read}}}}
	grants := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{read}}, {Repo: docs, Actions: []domain.ForgeAction{read, push}}}
	repos, changes, err := task.AccessChange(grants)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := domain.ResolveGrants(grants, shop); !slices.EqualFunc(repos, want, func(a, b domain.TaskRepo) bool { return a.Repo == b.Repo && slices.Equal(a.Actions, b.Actions) }) {
		t.Errorf("repos %+v, want what ResolveGrants makes, %+v", repos, want)
	}
	want := []string{"Removes push on example-org/shop-web", "Adds read and push on example-org/docs-site", "Removes read on git.example.org/team/wiki"}
	if got := domain.AccessLines(changes, nil); !slices.Equal(got, want) {
		t.Errorf("lines %q, want %q", got, want)
	}
	if _, same, _ := task.AccessChange(domain.GrantsOf(task.Repos, shop)); !slices.Equal(domain.AccessLines(same, nil), []string{"No change to access."}) {
		t.Errorf("the same grants: %q", domain.AccessLines(same, nil))
	}
}
