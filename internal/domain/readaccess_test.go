package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// Access is the one answer to what a task may do on a repository: its grant there, else read on a member of its read
// set when it holds access on its own repository. A read set member never gives push or alerts, and a Try reads.
func TestATasksAccessIsItsGrantElseReadOnAReadSetMember(t *testing.T) {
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
		wantReadsMembers(t, tk, reads, []domain.Repo{api, kit, skill}, readScope)
		if got := tk.Access(other, reads); got != nil {
			t.Errorf("task %s on a repository off its read set: %v", tk.ID, got)
		}
		if got := tk.GrantedIn(reads); !slices.Equal(got, []domain.Repo{web, kit, skill, api}) {
			t.Errorf("task %s reaches %v", tk.ID, got)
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

// wantReadsMembers checks that tk reads each member and no more, with a token that asks scope.
func wantReadsMembers(t *testing.T, tk domain.Task, reads domain.ReadSet, members []domain.Repo, scope domain.ForgeScope) {
	t.Helper()
	for _, m := range members {
		if got := tk.Access(m, reads); !slices.Equal(got, []domain.ForgeAction{domain.ForgeRead}) {
			t.Errorf("task %s on %s: %v, want read alone", tk.ID, m.Path, got)
		}
		if got := tk.ForgeScope(m, reads); got != scope {
			t.Errorf("task %s token on %s asks %+v, want %+v", tk.ID, m.Path, got, scope)
		}
	}
}

// A repository the repository settings read opens its GitHub API paths to read, as a granted read does, and to nothing
// for a task with no access on its own repository.
func TestAPIGrantsOpenARepositoryTheRepositorySettingsReadToReadOnly(t *testing.T) {
	web := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-web-app"}
	api := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-api-app"}
	reads := domain.NewReadSet(web, nil, nil).WithSpecReads([]domain.Repo{api})
	installed := func() ([]domain.Repo, error) { return []domain.Repo{web, api}, nil }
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
