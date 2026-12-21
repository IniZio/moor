package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var mapRule = domain.PushRule{Branches: []string{"main"}, Paths: []string{"repos/*/project-map/**"}}

func TestAPushRuleAloneGivesTheTokenPushButNotPlainPush(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	grants := []domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{mapRule}}}
	repos, err := domain.ResolveGrants(grants, shop)
	if err != nil {
		t.Fatal(err)
	}
	task := domain.Task{Repo: shop, Repos: repos}
	if got := task.ForgeScope(osAgent).Contents; got != domain.AccessWrite {
		t.Errorf("contents scope %q, want write: a rule pushes", got)
	}
	pushes := task.DefaultPushes()
	if len(pushes) != 1 || !pushes[0].Only || len(pushes[0].Rules) != 1 || !slices.Equal(pushes[0].Rules[0].Branches, mapRule.Branches) {
		t.Fatalf("default pushes %+v, want one rule-only grant naming main", pushes)
	}
	back := domain.GrantsOf(repos, shop)
	if len(back) != 1 || slices.Contains(back[0].Actions, domain.ForgePush) || len(back[0].Pushes) != 1 {
		t.Fatalf("GrantsOf %+v, want read and the rule, no plain push", back)
	}
}

func TestAPushRuleBesidePlainPushLeavesPlainPushAlone(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	grants := []domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}, Pushes: []domain.PushRule{mapRule}}}
	repos, err := domain.ResolveGrants(grants, shop)
	if err != nil {
		t.Fatal(err)
	}
	if got := (domain.Task{Repo: shop, Repos: repos}).DefaultPushes(); len(got) != 1 || got[0].Only {
		t.Fatalf("default pushes %+v, want a rule beside plain push", got)
	}
	if back := domain.GrantsOf(repos, shop); !slices.Contains(back[0].Actions, domain.ForgePush) {
		t.Fatalf("GrantsOf dropped plain push: %+v", back)
	}
}

func TestAPushRuleNeedsBranchesAndValidPathsAndNotBesidePushDefault(t *testing.T) {
	read := []domain.ForgeAction{domain.ForgeRead}
	for name, g := range map[string]domain.ForgeGrant{
		"no branches":        {Repo: osAgent, Actions: read, Pushes: []domain.PushRule{{Paths: []string{"docs/**"}}}},
		"an empty branch":    {Repo: osAgent, Actions: read, Pushes: []domain.PushRule{{Branches: []string{""}}}},
		"a bad glob":         {Repo: osAgent, Actions: read, Pushes: []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"docs/[a"}}}},
		"both spellings":     {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"docs/**"}, Pushes: []domain.PushRule{mapRule}},
		"pull_request alone": {Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePullRequest}, Pushes: []domain.PushRule{mapRule}},
	} {
		err := domain.ValidateGrants([]domain.ForgeGrant{g})
		if !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("%s: %v", name, err)
		}
	}
	err := domain.ValidateGrants([]domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"docs/**"}, Pushes: []domain.PushRule{mapRule}}})
	if err == nil || !strings.Contains(err.Error(), "push_default") || !strings.Contains(err.Error(), "push rule") || !strings.Contains(err.Error(), "oursky/os-agent") {
		t.Errorf("both spellings: %v, want a message naming both and the repository", err)
	}
}

func TestAPushRuleGrantIsValidWithoutPlainPush(t *testing.T) {
	g := domain.ForgeGrant{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{mapRule, {Branches: []string{"docs"}}}}
	if err := domain.ValidateGrants([]domain.ForgeGrant{g}); err != nil {
		t.Fatal(err)
	}
}

func TestAddingOrDroppingAPushRuleIsAnAccessChange(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	push := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	task := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop}, {Repo: osAgent, Actions: push}}}
	_, changes, err := task.AccessChange([]domain.ForgeGrant{{Repo: osAgent, Actions: push, Pushes: []domain.PushRule{mapRule}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := domain.AccessLines(changes, nil), []string{"Adds push to main, only repos/*/project-map/** on oursky/os-agent"}; !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
	granted := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop}, {Repo: osAgent, Actions: push, Pushes: []domain.PushRule{mapRule}}}}
	_, changes, _ = granted.AccessChange([]domain.ForgeGrant{{Repo: osAgent, Actions: push}})
	if got, want := domain.AccessLines(changes, nil), []string{"Removes push to main, only repos/*/project-map/** on oursky/os-agent"}; !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
}

func TestDroppingPlainPushBesideARuleIsAnAccessChange(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	both := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	task := domain.Task{Repo: shop, Repos: []domain.TaskRepo{{Repo: shop}, {Repo: osAgent, Actions: both, Pushes: []domain.PushRule{mapRule}}}}
	_, changes, err := task.AccessChange([]domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{mapRule}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := domain.AccessLines(changes, nil), []string{"Removes push on oursky/os-agent"}; !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
}

func TestADefaultPushGrantSaysWhatAPushToABranchMayChange(t *testing.T) {
	g := domain.DefaultPush{Repo: osAgent, Paths: []string{"docs/**"}, Rules: []domain.PushRule{
		{Branches: []string{"Release"}, Paths: []string{"notes/**"}}, {Branches: []string{"free"}},
	}}
	for _, c := range []struct {
		branch    string
		isDefault bool
		paths     []string
		any, ok   bool
	}{
		{"main", true, []string{"docs/**"}, false, true},
		{"main", false, nil, false, false},
		{"release", false, []string{"notes/**"}, false, true},
		{"free", false, nil, true, true},
	} {
		paths, any, ok := g.PathsFor(c.branch, c.isDefault)
		if !slices.Equal(paths, c.paths) || any != c.any || ok != c.ok {
			t.Errorf("%s default=%v: %v %v %v, want %v %v %v", c.branch, c.isDefault, paths, any, ok, c.paths, c.any, c.ok)
		}
	}
}

func TestASamePermissionsCountsPushRules(t *testing.T) {
	spec := func(rules ...domain.PushRule) domain.TaskSpec {
		return domain.TaskSpec{Forge: []domain.ForgeGrant{{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: rules}}}
	}
	if spec(mapRule).SamePermissions(spec()) || spec(mapRule).SamePermissions(spec(domain.PushRule{Branches: []string{"main"}})) {
		t.Error("a rule that differs reads as the same permissions")
	}
	if !spec(mapRule).SamePermissions(spec(mapRule)) {
		t.Error("the same rule reads as a change")
	}
}

func TestAnOwnSpecKeepsItsPushRules(t *testing.T) {
	g := domain.ForgeGrant{Repo: osAgent, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{mapRule, {Branches: []string{"docs", "wiki"}}}}
	text := domain.OwnSpecText(domain.OwnSpecForm{Prompt: "merge cases", Forge: []domain.ForgeGrant{g}})
	if !strings.Contains(text, "push") || strings.Contains(text, "push_default") {
		t.Fatalf("own spec text:\n%s", text)
	}
}

func TestTheFormDoesNotShowAGrantWithPushRules(t *testing.T) {
	spec := domain.TaskSpec{Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{mapRule}}}}
	if _, why := domain.FormOf(spec); why == "" {
		t.Error("the form shows a grant whose push rules it would drop")
	}
}
