package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskSeenByAProxyThatJudgesNoRulesPushesNowhereARuleIs(t *testing.T) {
	started := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs-site"}
	rule := []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"notes/**"}}}
	repos, err := domain.ResolveGrants([]domain.ForgeGrant{
		{Here: true, Actions: []domain.ForgeAction{domain.ForgePush}, Pushes: rule},
		{Repo: docs, Pushes: rule},
	}, started)
	if err != nil {
		t.Fatal(err)
	}
	old := domain.Task{Repo: started, Repos: repos}.WithoutPushRules()
	for _, r := range []domain.Repo{started, docs} {
		if slices.Contains(old.Grant(r), domain.ForgePush) || old.ForgeScope(r, domain.ReadSet{}).Contents == domain.AccessWrite {
			t.Errorf("%s: %v asks %s, want no push", r, old.Grant(r), old.ForgeScope(r, domain.ReadSet{}))
		}
	}
	if len(old.PushRepos())+len(old.DefaultPushes()) != 0 {
		t.Errorf("push targets %v and grants %+v, want none", old.PushRepos(), old.DefaultPushes())
	}
	if now := (domain.Task{Repo: started, Repos: repos}); len(now.PushRepos()) != 1 || len(now.DefaultPushes()) != 2 {
		t.Errorf("a proxy that judges rules gets %v and %+v", now.PushRepos(), now.DefaultPushes())
	}
}
