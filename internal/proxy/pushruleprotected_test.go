package proxy_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// protectedRuleRig is ruleRig with the organisation's protected_branches set to protected.
func protectedRuleRig(t *testing.T, rules []wire.PushRule, protected ...string) (*rig, homeForge) {
	t.Helper()
	f := newHomeForge(t)
	g, _ := pushGrantedRig(t, func(p *wire.Policy) {
		*p = readPolicy(1, f.host, "oursky/os-agent", "example-org/docs-site")
		p.DefaultBranch = "main"
		p.ProtectedBranches = protected
		p.Pushes = []wire.PushTarget{{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "main"}}
		p.DefaultPush = []wire.DefaultPush{{Host: "github.com", Path: "oursky/os-agent", Rules: rules, Only: true}}
	})
	return g, f
}

func TestARuleDoesNotOpenABranchTheSettingsProtect(t *testing.T) {
	g, f := protectedRuleRig(t, []wire.PushRule{{Branches: []string{"develop"}}}, "develop")
	before := f.branchOn(t, "develop")
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "develop", "origin/develop")
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "readme")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "develop")
	if ok {
		t.Fatalf("a rule pushed to protected develop: %s", out)
	}
	if !strings.Contains(out, "protected_branches") {
		t.Errorf("the refusal does not name protected_branches: %s", out)
	}
	if got := f.head(t, "develop"); got != before {
		t.Fatalf("develop moved to %s", got)
	}
}

func TestARuleOnTheDefaultBranchStillPassesWhenTheSettingsProtectIt(t *testing.T) {
	g, f := protectedRuleRig(t, mapsOnMain(), "main")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/pilot/project-map/new.feature", "Feature: checkout\n")
	commitAll(t, dir, "add cases")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main"); !ok {
		t.Fatalf("a push to main the rule allows was refused: %s", out)
	}
}
