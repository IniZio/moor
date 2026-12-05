package settings_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// TestATaskFetchesWithItsForgeCredentialsTheRepositoriesItsActionsReach pins which repositories a task's Box proxy
// sends a git fetch of with the forge's GitHub App token, which is what the portal prefetches.
func TestATaskFetchesWithItsForgeCredentialsTheRepositoriesItsActionsReach(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "app github set\nsecretkey github/private_key PEM\ngitrule git github.com github\n")
	lib := domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	cases := []struct {
		name     string
		grants   []domain.ForgeGrant
		own, lib bool
	}{
		{"a spec granting . read", []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}, true, false},
		{"a spec granting . push and pull_request", []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}, true, false},
		{"a spec or a free prompt with no grant", nil, false, false},
		{"a spec granting another repository alone", []domain.ForgeGrant{{Repo: lib, Actions: []domain.ForgeAction{domain.ForgeRead}}}, false, true},
		{"a spec granting both", []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: lib, Actions: []domain.ForgeAction{domain.ForgeRead}}}, true, true},
	}
	for _, c := range cases {
		p := taskPolicy(t, f, c.grants)
		if own, other := p.FetchesWithCredentials(repo), p.FetchesWithCredentials(lib); own != c.own || other != c.lib {
			t.Errorf("%s: fetches its own repository with credentials %v and shop-lib %v, want %v and %v", c.name, own, other, c.own, c.lib)
		}
	}
	if taskPolicy(t, f, nil).FetchesWithCredentials(domain.Repo{Host: "github.com", Path: "example-org/elsewhere"}) {
		t.Error("a repository off the read set is fetched with credentials")
	}
}

func TestACredentialThatIsNoGitHubAppIsAddedWithNoGrant(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "secret checkout s3cr3t\n")
	f.save(t, 1, "cred checkout set\ngitrule git github.com checkout\n")
	if !taskPolicy(t, f, nil).FetchesWithCredentials(repo) {
		t.Fatal("a task with no grant does not fetch its repository with a credential that is no GitHub App")
	}
}

func taskPolicy(t *testing.T, f fixture, grants []domain.ForgeGrant) domain.Policy {
	t.Helper()
	repos, err := domain.ResolveGrants(grants, repo)
	if err != nil {
		t.Fatal(err)
	}
	task := domain.Task{Repo: repo, Repos: repos}
	rs := reads.WithGrants(repos)
	p, err := f.svc.Policy(context.Background(), domain.BoxProxy, domain.Rule{}, rs, task.GrantedIn(rs))
	if err != nil {
		t.Fatal(err)
	}
	return p
}
