package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestABoxsLinesReadGitHubGrantsAsATaskSpecDoes(t *testing.T) {
	got, err := yamlfile.ParseBoxSpec(yml("permissions:", "  hosts: [docs.example.org]", "  forge:", "    \".\": [read, push]", "    example-org/docs:", "      - read", "      - push: {branches: [main], paths: [docs/**]}"))
	if err != nil || len(got.Hosts) != 1 || len(got.Forge) != 2 {
		t.Fatalf("read %+v, %v, want a host and two grants", got, err)
	}
	if g := got.Forge[0]; !g.Here || len(g.Actions) != 2 {
		t.Errorf("the \".\" grant read as %+v", g)
	}
	if g := got.Forge[1]; g.Repo.Path != "example-org/docs" || len(g.Pushes) != 1 || g.Pushes[0].Branches[0] != "main" {
		t.Errorf("the docs grant read as %+v", g)
	}
}

func TestABoxsLinesRefuseAGrantATaskSpecWouldAndKeysTheyDoNotTake(t *testing.T) {
	for text, want := range map[string]string{
		"permissions:\n  forge:\n    \".\": [write]\n":          "unknown GitHub access",
		"permissions:\n  forge:\n    \".\": [pull_request]\n":   "needs push",
		"permissions:\n  forge:\n    - read\n":                  "a map from a repository",
		"permissions:\n  push_default:\n    \".\": [docs/**]\n": "push_default",
		"permissions:\n  tasks: [check]\n":                      "tasks",
	} {
		_, err := yamlfile.ParseBoxSpec([]byte(text))
		var pe yamlfile.ParseErrors
		if !errors.As(err, &pe) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want a refusal naming %q", text, err, want)
		}
	}
	if got, err := yamlfile.ParseBoxSpec([]byte("permissions:\n  forge:\n")); err != nil || len(got.Forge) != 0 {
		t.Errorf("an empty forge read as %+v, %v, want no grant", got, err)
	}
}

func TestTheBoxLinesExampleReadsAsAHostWithEntriesAndAGrant(t *testing.T) {
	got, err := yamlfile.ParseBoxSpec([]byte(domain.BoxLinesExample))
	if err != nil || len(got.Hosts) != 1 || len(got.Hosts[0].Allow) == 0 || len(got.Forge) != 1 {
		t.Fatalf("read %+v, %v, want one host with an allow list and one grant", got, err)
	}
}
