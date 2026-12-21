package proxy_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// ruleRig is defaultPushRig with the grant on os-agent given as it is: push rules, and whether they are all it has.
func ruleRig(t *testing.T, rules []wire.PushRule, only bool) (*rig, homeForge) {
	t.Helper()
	f := newHomeForge(t)
	g, _ := pushGrantedRig(t, func(p *wire.Policy) {
		*p = readPolicy(1, f.host, "oursky/os-agent", "example-org/docs-site")
		p.DefaultBranch = "main"
		p.Pushes = []wire.PushTarget{
			{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "main"},
			{Host: "github.com", Path: "example-org/docs-site", DefaultBranch: "main"},
		}
		p.DefaultPush = []wire.DefaultPush{{Host: "github.com", Path: "oursky/os-agent", Rules: rules, Only: only}}
	})
	return g, f
}

// branchOn makes branch on the forge's os-agent, at its main.
func (f homeForge) branchOn(t *testing.T, branch string) string {
	t.Helper()
	bare := filepath.Join(f.root, "oursky/os-agent.git")
	runGit(t, bare, "branch", branch, "main")
	return strings.TrimSpace(runGit(t, bare, "rev-parse", branch))
}

func (f homeForge) head(t *testing.T, branch string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, filepath.Join(f.root, "oursky/os-agent.git"), "rev-parse", branch))
}

func mapsOnMain() []wire.PushRule {
	return []wire.PushRule{{Branches: []string{"main"}, Paths: []string{casesGlob}}}
}

func TestARuleOnMainPassesAFastForwardWithinItsPaths(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: sign in\n  Scenario: wrong password\n")
	writeFile(t, dir, "repos/pilot/project-map/new.feature", "Feature: checkout\n")
	commitAll(t, dir, "add cases")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main"); !ok {
		t.Fatalf("a push to main the rule allows was refused: %s", out)
	}
	if got, want := f.main(t, "oursky/os-agent"), headOf(t, dir); got != want {
		t.Fatalf("main on the forge is %s, want the pushed %s", got, want)
	}
}

func TestARuleOnMainRefusesAPathOutsideItsPathsNamingIt(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	before := f.main(t, "oursky/os-agent")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "cases and readme")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main")
	if ok {
		t.Fatalf("a push changing README.md passed: %s", out)
	}
	for _, want := range []string{"README.md", "push rule", casesGlob} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not name %q: %s", want, out)
		}
	}
	if got := f.main(t, "oursky/os-agent"); got != before {
		t.Fatalf("main moved to %s", got)
	}
}

func TestARuleOnMainRefusesAForcePush(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	before := f.main(t, "oursky/os-agent")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: rewritten\n")
	runGit(t, dir, "commit", "-q", "-a", "--amend", "-m", "rewritten home")
	out, ok := g.gitPush(t, dir, "--force", f.url("oursky/os-agent"), "main")
	if ok || !strings.Contains(out, "fast-forward") {
		t.Fatalf("a force push to main was not refused as no fast-forward: %s", out)
	}
	if got := f.main(t, "oursky/os-agent"); got != before {
		t.Fatalf("main moved to %s", got)
	}
}

func TestARuleOnMainDoesNotAllowDeletingIt(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	dir := f.clone(t, "oursky/os-agent")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), ":main"); ok || !strings.Contains(out, refusedDelete) {
		t.Fatalf("a delete of main was not refused: %s", out)
	}
}

func TestARuleOnAnotherRepositoryDoesNotOpenMain(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	dir := f.clone(t, "example-org/docs-site")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	commitAll(t, dir, "cases")
	if out, ok := g.gitPush(t, dir, f.url("example-org/docs-site"), "main"); ok || !strings.Contains(out, refusedDefault) {
		t.Fatalf("a push to docs-site main was not refused: %s", out)
	}
}

func TestARuleThatDoesNotListTheDefaultBranchLeavesItClosed(t *testing.T) {
	g, f := ruleRig(t, []wire.PushRule{{Branches: []string{"docs"}}}, false)
	f.branchOn(t, "docs")
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: changed\n")
	commitAll(t, dir, "cases")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main"); ok || !strings.Contains(out, refusedDefault) {
		t.Fatalf("a push to main was not refused: %s", out)
	}
}

func docsRules() []wire.PushRule {
	return []wire.PushRule{{Branches: []string{"docs"}, Paths: []string{"notes/**"}}}
}

func TestARuleOnABranchThatIsNotTheDefaultHoldsItsPaths(t *testing.T) {
	for name, only := range map[string]bool{"with plain push": false, "only the rule": true} {
		t.Run(name, func(t *testing.T) { holdsDocsPaths(t, only) })
	}
}

func holdsDocsPaths(t *testing.T, only bool) {
	t.Helper()
	g, f := ruleRig(t, docsRules(), only)
	f.branchOn(t, "docs")
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "docs", "origin/docs")
	writeFile(t, dir, "notes/a.md", "a\n")
	commitAll(t, dir, "note")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "docs"); !ok {
		t.Fatalf("a push to docs within its paths was refused: %s", out)
	}
	if got, want := f.head(t, "docs"), headOf(t, dir); got != want {
		t.Fatalf("docs on the forge is %s, want %s", got, want)
	}
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "readme")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "docs")
	if ok || !strings.Contains(out, "README.md") || !strings.Contains(out, "notes/**") {
		t.Fatalf("a push to docs outside its paths passed or does not name the path: %v %s", ok, out)
	}
}

func TestARuleOnABranchWithNoPathsAllowsAnyPathButNotAForcePush(t *testing.T) {
	g, f := ruleRig(t, []wire.PushRule{{Branches: []string{"docs"}}}, true)
	f.branchOn(t, "docs")
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "docs", "origin/docs")
	writeFile(t, dir, "README.md", "changed\n")
	commitAll(t, dir, "readme")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "docs"); !ok {
		t.Fatalf("a push to docs with no paths was refused: %s", out)
	}
	runGit(t, dir, "commit", "-q", "--amend", "-m", "again")
	if out, ok := g.gitPush(t, dir, "--force", f.url("oursky/os-agent"), "docs"); ok || !strings.Contains(out, "fast-forward") {
		t.Fatalf("a force push to docs passed: %s", out)
	}
}

func TestARuleOnlyGrantRefusesABranchItDoesNotList(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), true)
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "feature")
	writeFile(t, dir, "x.txt", "x\n")
	commitAll(t, dir, "x")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "feature")
	if ok || !strings.Contains(out, "push rule") || !strings.Contains(out, "main") {
		t.Fatalf("a push to a branch no rule lists passed or does not name the rules: %v %s", ok, out)
	}
}

func TestARuleBesidePlainPushStillLetsOtherBranchesGo(t *testing.T) {
	g, f := ruleRig(t, mapsOnMain(), false)
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "feature")
	writeFile(t, dir, "x.txt", "x\n")
	commitAll(t, dir, "x")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "feature"); !ok {
		t.Fatalf("a push to a new branch beside a rule was refused: %s", out)
	}
}

func TestARuleDoesNotCreateABranchItNames(t *testing.T) {
	g, f := ruleRig(t, docsRules(), false)
	dir := f.clone(t, "oursky/os-agent")
	runGit(t, dir, "checkout", "-q", "-b", "docs")
	writeFile(t, dir, "notes/a.md", "a\n")
	commitAll(t, dir, "note")
	out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "docs")
	if ok || !strings.Contains(out, "push rule") {
		t.Fatalf("a push that creates docs passed or does not name the rule: %v %s", ok, out)
	}
}

func TestARuleBranchIsMatchedWithoutCase(t *testing.T) {
	g, f := ruleRig(t, []wire.PushRule{{Branches: []string{"Main"}, Paths: []string{casesGlob}}}, true)
	dir := f.clone(t, "oursky/os-agent")
	writeFile(t, dir, "repos/hkfc/project-map/cases.feature", "Feature: more\n")
	commitAll(t, dir, "cases")
	if out, ok := g.gitPush(t, dir, f.url("oursky/os-agent"), "main"); !ok {
		t.Fatalf("a rule naming Main did not allow main: %s", out)
	}
}
