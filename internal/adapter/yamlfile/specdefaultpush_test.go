package yamlfile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestASpecGrantsPushDefaultPathsOnARepositoryItPushes(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:",
		"    oursky/os-agent: [read, push]", "  push_default:", `    oursky/os-agent: ["repos/*/project-map/**"]`, "prompt: p"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forge) != 1 || !slices.Equal(got.Forge[0].DefaultPaths, []string{"repos/*/project-map/**"}) {
		t.Fatalf("forge %+v", got.Forge)
	}
}

func TestAnOwnSpecKeepsItsPushDefaultPaths(t *testing.T) {
	grant := domain.ForgeGrant{Repo: domain.Repo{Host: "github.com", Path: "oursky/os-agent"}, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"repos/*/project-map/**"}}
	got, err := yamlfile.ParseTaskSpec([]byte(domain.OwnSpecText(domain.OwnSpecForm{Prompt: "merge cases", Forge: []domain.ForgeGrant{grant}})))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Forge) != 1 || !slices.Equal(got.Forge[0].DefaultPaths, grant.DefaultPaths) {
		t.Fatalf("forge %+v", got.Forge)
	}
}

func TestAPushDefaultOnARepositoryWithoutAForgeEntryIsRefused(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:",
		"    oursky/os-agent: [read, push]", "  push_default:", `    example-org/docs: ["**"]`, "prompt: p"))
	if err == nil || !strings.Contains(err.Error(), "push_default") || !strings.Contains(err.Error(), "example-org/docs") {
		t.Fatalf("got %v", err)
	}
}
