package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// Access is the one answer to what a task may do on a repository: its grant there, else read on a repository its
// repository settings read when it holds access on its own repository. A submodule or pinned skill source gets nothing
// from Access and asks no token scope, yet its proxy still fetches it with git. A Try reads.
func TestATasksAccessIsItsGrantElseReadOnARepositoryItsRepositorySettingsRead(t *testing.T) {
	r := domain.AccessRead
	web := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-web-app"}
	api := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-api-app"}
	kit := domain.Repo{Host: "github.com", Path: "oursky/ui-kit"}
	skill := domain.Repo{Host: "github.com", Path: "oursky/skills"}
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	reads := domain.NewReadSet(web, []domain.Repo{kit}, []domain.Repo{skill}).WithSpecReads([]domain.Repo{api})
	pushes := domain.Task{ID: "1", Repo: web, Repos: []domain.TaskRepo{{Repo: web, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgeAlerts}}}}
	prompt := domain.Task{ID: "2", Repo: web, Repos: []domain.TaskRepo{{Repo: web, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	blind := domain.Task{ID: "3", Repo: web, Repos: []domain.TaskRepo{{Repo: web}}}
	try := pushes
	try.ArmRun = "9"
	readScope := domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r}
	for _, tk := range []domain.Task{pushes, prompt, try} {
		wantAccess(t, tk, reads, api, []domain.ForgeAction{domain.ForgeRead}, readScope)
		for _, m := range []domain.Repo{kit, skill, other} {
			wantAccess(t, tk, reads, m, nil, domain.ForgeScope{})
		}
		if got := tk.GrantedIn(reads); !slices.Equal(got, []domain.Repo{web, kit, skill, api}) {
			t.Errorf("task %s fetches %v with its credentials, want its own repository, the submodule, the pin and the listed one", tk.ID, got)
		}
	}
	if got, want := try.ForgeScope(web, reads), domain.ScopeOf(pushes.Repos[0].Actions).ReadOnly(); got != want {
		t.Errorf("a Try's token on its own repository asks %+v, want %+v", got, want)
	}
	for _, m := range []domain.Repo{api, kit, skill} {
		if got := blind.Access(m, reads); got != nil {
			t.Errorf("a task with no access on its own repository reaches %s: %v", m.Path, got)
		}
	}
	if got := blind.GrantedIn(reads); got != nil {
		t.Errorf("a task with no access on its own repository reaches %v", got)
	}
}

// A submodule or pinned skill source that the repository settings also read gets the read list's access.
func TestASubmoduleOrPinTheRepositorySettingsAlsoReadGetsTheReadListsAccess(t *testing.T) {
	web := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-web-app"}
	kit := domain.Repo{Host: "github.com", Path: "oursky/ui-kit"}
	skill := domain.Repo{Host: "github.com", Path: "oursky/skills"}
	reads := domain.NewReadSet(web, []domain.Repo{kit}, []domain.Repo{skill}).WithSpecReads([]domain.Repo{kit, skill})
	tk := domain.Task{ID: "1", Repo: web, Repos: []domain.TaskRepo{{Repo: web, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	r := domain.AccessRead
	for _, m := range []domain.Repo{kit, skill} {
		wantAccess(t, tk, reads, m, []domain.ForgeAction{domain.ForgeRead}, domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r})
	}
}

// wantAccess checks that tk's access on m is want, with a token that asks scope.
func wantAccess(t *testing.T, tk domain.Task, reads domain.ReadSet, m domain.Repo, want []domain.ForgeAction, scope domain.ForgeScope) {
	t.Helper()
	if got := tk.Access(m, reads); !slices.Equal(got, want) {
		t.Errorf("task %s on %s: %v, want %v", tk.ID, m.Path, got, want)
	}
	if got := tk.ForgeScope(m, reads); got != scope {
		t.Errorf("task %s token on %s asks %+v, want %+v", tk.ID, m.Path, got, scope)
	}
}

// A repository the repository settings read opens its GitHub API paths to read, as a granted read does, and to nothing
// for a task with no access on its own repository. A submodule or pinned skill source opens none.
func TestAPIGrantsOpenARepositoryTheRepositorySettingsReadToReadOnly(t *testing.T) {
	web := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-web-app"}
	api := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-api-app"}
	kit := domain.Repo{Host: "github.com", Path: "oursky/ui-kit"}
	skill := domain.Repo{Host: "github.com", Path: "oursky/skills"}
	reads := domain.NewReadSet(web, []domain.Repo{kit}, []domain.Repo{skill}).WithSpecReads([]domain.Repo{api})
	installed := func() ([]domain.Repo, error) { return []domain.Repo{web, api, kit, skill}, nil }
	saved := domain.Task{Repo: web, Repos: []domain.TaskRepo{{Repo: web, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}}
	got, err := saved.APIGrants(reads, installed)
	if err != nil || len(got) != 1 || got[0].Repo != api || !slices.Equal(got[0].Actions, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("API grants %+v, %v; want read on the api repository alone", got, err)
	}
	blind := domain.Task{Repo: web, Repos: []domain.TaskRepo{{Repo: web}}}
	if got, err := blind.APIGrants(reads, installed); err != nil || len(got) != 0 {
		t.Errorf("a task with no access on its own repository opens %+v, %v", got, err)
	}
}
