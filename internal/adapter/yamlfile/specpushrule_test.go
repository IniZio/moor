package yamlfile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func pushRuleSpec(forge ...string) []byte {
	head := []string{"name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:"}
	return yml(append(append(head, forge...), "prompt: p")...)
}

func TestASpecGivesAPushRuleInsideARepositorysGrant(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(pushRuleSpec(
		"    oursky/os-agent:", "      - read", "      - push: {branches: [main], paths: [\"repos/**/project-map/**\"]}"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forge) != 1 {
		t.Fatalf("forge %+v", got.Forge)
	}
	g := got.Forge[0]
	if !slices.Equal(g.Actions, []domain.ForgeAction{domain.ForgeRead}) || len(g.Pushes) != 1 ||
		!slices.Equal(g.Pushes[0].Branches, []string{"main"}) || !slices.Equal(g.Pushes[0].Paths, []string{"repos/**/project-map/**"}) {
		t.Fatalf("grant %+v, want read and one rule on main with its paths", g)
	}
}

func TestAGrantMayHoldPlainPushAndSeveralPushRules(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(pushRuleSpec(
		"    oursky/os-agent:", "      - read", "      - push", "      - push: {branches: [main]}", "      - push: {branches: [docs, wiki], paths: [\"notes/**\"]}"))
	if err != nil {
		t.Fatal(err)
	}
	g := got.Forge[0]
	if !slices.Equal(g.Actions, []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}) || len(g.Pushes) != 2 ||
		g.Pushes[0].Paths != nil || !slices.Equal(g.Pushes[1].Branches, []string{"docs", "wiki"}) {
		t.Fatalf("grant %+v", g)
	}
}

func TestTheOldPushDefaultKeyIsStillReadAndGivesTheSameEnforcementShape(t *testing.T) {
	old, err := yamlfile.ParseTaskSpec(pushRuleSpec("    oursky/os-agent: [read, push]", "  push_default:", "    oursky/os-agent: [\"docs/**\"]"))
	if err != nil {
		t.Fatal(err)
	}
	rule, err := yamlfile.ParseTaskSpec(pushRuleSpec("    oursky/os-agent:", "      - read", "      - push: {branches: [main], paths: [\"docs/**\"]}"))
	if err != nil {
		t.Fatal(err)
	}
	repos := func(s domain.TaskSpec) []domain.DefaultPush {
		rs, err := domain.ResolveGrants(s.Forge, domain.Repo{Host: "github.com", Path: "example-org/shop-web"})
		if err != nil {
			t.Fatal(err)
		}
		return domain.Task{Repos: rs}.DefaultPushes()
	}
	o, n := repos(old), repos(rule)
	if len(o) != 1 || len(n) != 1 || o[0].Repo != n[0].Repo {
		t.Fatalf("old %+v, new %+v", o, n)
	}
	// Each reads into the one policy shape: a grant on os-agent whose rules decide the branches it names.
	if p, any, ok := o[0].PathsFor("main", true); !ok || any || !slices.Equal(p, []string{"docs/**"}) {
		t.Errorf("old: %v %v %v", p, any, ok)
	}
	if p, any, ok := n[0].PathsFor("main", true); !ok || any || !slices.Equal(p, []string{"docs/**"}) {
		t.Errorf("new: %v %v %v", p, any, ok)
	}
}

func TestAPushRuleAndPushDefaultOnTheSameRepositoryAreRefused(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(pushRuleSpec(
		"    oursky/os-agent:", "      - read", "      - push", "      - push: {branches: [main], paths: [\"docs/**\"]}",
		"  push_default:", "    oursky/os-agent: [\"docs/**\"]"))
	if err == nil {
		t.Fatal("a spec with both spellings on one repository was accepted")
	}
	for _, want := range []string{"push_default", "push rule", "oursky/os-agent"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}

func TestAPushRuleOnOneRepositoryAndPushDefaultOnAnotherAreBothRead(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(pushRuleSpec(
		"    oursky/os-agent: [read, push]", "    example-org/docs:", "      - push: {branches: [main]}",
		"  push_default:", "    oursky/os-agent: [\"docs/**\"]"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forge) != 2 || len(got.Forge[0].DefaultPaths) != 1 || len(got.Forge[1].Pushes) != 1 {
		t.Fatalf("forge %+v", got.Forge)
	}
}

func TestAPushRuleWithNoBranchesIsRefused(t *testing.T) {
	for name, rule := range map[string]string{
		"no key":        "{paths: [\"docs/**\"]}",
		"empty":         "{branches: [], paths: [\"docs/**\"]}",
		"an empty rule": "{}",
		"null":          "~",
	} {
		_, err := yamlfile.ParseTaskSpec(pushRuleSpec("    oursky/os-agent:", "      - read", "      - push: "+rule))
		if err == nil || !strings.Contains(err.Error(), "branch") {
			t.Errorf("%s: %v, want a refusal that names branches", name, err)
		}
	}
}

func TestAPushRuleWithAnUnknownKeyOrBadPathIsRefused(t *testing.T) {
	for name, item := range map[string]string{
		"unknown key":   "- push: {branches: [main], path: [x]}",
		"bad glob":      "- push: {branches: [main], paths: [\"/abs\"]}",
		"paths a text":  "- push: {branches: [main], paths: docs}",
		"two keys":      "- {push: {branches: [main]}, read: {}}",
		"another name":  "- pull_request: {branches: [main]}",
		"empty branch":  "- push: {branches: [\"\"]}",
		"branches text": "- push: {branches: main}",
	} {
		if _, err := yamlfile.ParseTaskSpec(pushRuleSpec("    oursky/os-agent:", "      - read", "      "+item)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAnOwnSpecKeepsItsPushRules(t *testing.T) {
	grant := domain.ForgeGrant{
		Repo: domain.Repo{Host: "github.com", Path: "oursky/os-agent"}, Actions: []domain.ForgeAction{domain.ForgeRead},
		Pushes: []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"repos/*/project-map/**"}}, {Branches: []string{"docs"}}},
	}
	got, err := yamlfile.ParseTaskSpec([]byte(domain.OwnSpecText(domain.OwnSpecForm{Prompt: "merge cases", Forge: []domain.ForgeGrant{grant}})))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forge) != 1 || len(got.Forge[0].Pushes) != 2 || !slices.Equal(got.Forge[0].Pushes[0].Paths, grant.Pushes[0].Paths) || !slices.Equal(got.Forge[0].Pushes[1].Branches, []string{"docs"}) {
		t.Fatalf("forge %+v", got.Forge)
	}
}

func TestAKeyedEditOfPermissionsForgeTakesAPushRule(t *testing.T) {
	text := yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:", "    # the home repository", "    oursky/os-agent: [read]", "prompt: p")
	item := "[read, {push: {branches: [main], paths: [\"docs/**\"]}}]"
	for key, value := range map[string]string{"permissions.forge.oursky/os-agent": item, "permissions.forge": "{oursky/os-agent: " + item + "}"} {
		edited, err := yamlfile.ApplyEdits(text, []domain.SpecEdit{{Key: key, Value: value}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := yamlfile.ParseTaskSpec(edited)
		if err != nil || len(got.Forge[0].Pushes) != 1 || got.Forge[0].Pushes[0].Branches[0] != "main" {
			t.Fatalf("%s: %v %+v:\n%s", key, err, got.Forge, edited)
		}
	}
}

func TestAKeyedEditCanTakeThePushRuleAwayAgain(t *testing.T) {
	text := yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:", "    oursky/os-agent: [read, {push: {branches: [main]}}]", "prompt: p")
	back, err := yamlfile.ApplyEdits(text, []domain.SpecEdit{{Key: "permissions.forge.oursky/os-agent", Value: "[read, push]"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := yamlfile.ParseTaskSpec(back); err != nil || len(got.Forge[0].Pushes) != 0 {
		t.Fatalf("%v: %+v", err, got.Forge)
	}
}

func TestASavedSpecKeepsItsOldPushDefaultTextWhenEditedElsewhere(t *testing.T) {
	text := "name: a\non:\n  workflow_dispatch:\npermissions:\n  forge:\n    oursky/os-agent: [read, push]\n  push_default:\n    oursky/os-agent: [\"docs/**\"]\nprompt: p\n"
	edited, err := yamlfile.ApplyEdits([]byte(text), []domain.SpecEdit{{Key: "prompt", Value: "q"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(edited), "push_default:\n    oursky/os-agent: [\"docs/**\"]") {
		t.Fatalf("an edit elsewhere rewrote the old key:\n%s", edited)
	}
}
