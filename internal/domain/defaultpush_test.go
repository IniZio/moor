package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var osAgent = domain.Repo{Host: "github.com", Path: "oursky/os-agent"}

func TestAPushDefaultGrantReachesTheTaskAndItsPolicyGrants(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	grants := []domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}, DefaultPaths: []string{"repos/*/project-map/**"}}}
	repos, err := domain.ResolveGrants(grants, shop)
	if err != nil {
		t.Fatal(err)
	}
	task := domain.Task{Repo: shop, Repos: repos}
	want := []domain.DefaultPush{{Repo: osAgent, Paths: []string{"repos/*/project-map/**"}}}
	if got := task.DefaultPushes(); len(got) != 1 || got[0].Repo != want[0].Repo || !slices.Equal(got[0].Paths, want[0].Paths) {
		t.Fatalf("default pushes %+v, want %+v", got, want)
	}
	if back := domain.GrantsOf(repos, shop); len(back) != 1 || !slices.Equal(back[0].DefaultPaths, grants[0].DefaultPaths) {
		t.Fatalf("GrantsOf lost the paths: %+v", back)
	}
}

func TestAddingOrDroppingAPushDefaultGrantIsAnAccessChange(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	push := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	task := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop}, {Repo: osAgent, Actions: push}}}
	_, changes, err := task.AccessChange([]domain.ForgeGrant{{Repo: osAgent, Actions: push, DefaultPaths: []string{"repos/*/project-map/**"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := domain.AccessLines(changes, nil), []string{"Adds default branch push of repos/*/project-map/** on oursky/os-agent"}; !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
	granted := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop}, {Repo: osAgent, Actions: push, DefaultPaths: []string{"repos/*/project-map/**"}}}}
	_, changes, _ = granted.AccessChange([]domain.ForgeGrant{{Repo: osAgent, Actions: push}})
	if got, want := domain.AccessLines(changes, nil), []string{"Removes default branch push of repos/*/project-map/** on oursky/os-agent"}; !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
}

func TestAPushDefaultGrantNeedsPushAndValidGlobs(t *testing.T) {
	for name, g := range map[string]domain.ForgeGrant{
		"no push":       {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, DefaultPaths: []string{"repos/**"}},
		"a bad glob":    {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"repos/[a"}},
		"absolute":      {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"/repos/**"}},
		"an empty glob": {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{""}},
	} {
		err := domain.ValidateGrants([]domain.ForgeGrant{g})
		if !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), "push_default") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
