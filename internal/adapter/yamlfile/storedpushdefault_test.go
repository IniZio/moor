package yamlfile_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestASavedSpecKeepsItsPushDefaultPaths(t *testing.T) {
	text := "name: Regression check\non:\n  workflow_dispatch:\npermissions:\n  forge:\n    \".\": [read]\n    oursky/os-agent: [read, push]\n" +
		"  push_default:\n    oursky/os-agent: [\"repos/*/project-map/**\"]\nprompt: p\n"
	files := yamlfile.StoredSpecs([]domain.StoredSpec{{File: "tasks/regression-check.yaml", SettingsVersion: domain.SettingsVersion{N: 14, Text: text}}})
	if len(files) != 1 || !files[0].Valid() {
		t.Fatalf("the saved spec reads as %+v, want it valid", files)
	}
	repos, err := domain.ResolveGrants(files[0].Spec.Forge, domain.Repo{Host: "github.com", Path: "oursky/hkfc"})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(repos, func(r domain.TaskRepo) bool { return r.Repo.Path == "oursky/os-agent" })
	if i < 0 || !slices.Equal(repos[i].DefaultPaths, []string{"repos/*/project-map/**"}) {
		t.Errorf("a Run of the saved spec reaches %+v, want os-agent with its push_default paths", repos)
	}
}
