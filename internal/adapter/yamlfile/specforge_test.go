package yamlfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestASpecGrantsForgeActionsPerRepositoryWithDotForTheStartedOne(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:",
		`    ".": [read, push, pull_request]`, "    oursky/handbook: [read]", "    forge.example/team/app: [read, comment]", "prompt: p"))
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.ForgeGrant{
		{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest}},
		{Repo: domain.Repo{Host: "github.com", Path: "oursky/handbook"}, Actions: []domain.ForgeAction{domain.ForgeRead}},
		{Repo: domain.Repo{Host: "forge.example", Path: "team/app"}, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgeComment}},
	}
	if !reflect.DeepEqual(got.Forge, want) {
		t.Fatalf("forge %+v\nwant  %+v", got.Forge, want)
	}
}

func TestASpecInTheOldListFormIsRefusedWithTheMapFormShown(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge: [push, pull_request]", "prompt: p"))
	if err == nil || !strings.Contains(err.Error(), `forge: {".": [push, pull_request]}`) {
		t.Fatalf("the list form gave %v", err)
	}
}

func TestTwoGrantedRepositoriesWithOneNameAreRefusedAskingForAName(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:",
		"    example-org/app: [read]", "    other-org/App: [read]", "prompt: p"))
	if err == nil || !strings.Contains(err.Error(), "other-org/app and example-org/app are both named app") || !strings.Contains(err.Error(), "ask for a name") {
		t.Fatalf("the same-name pair gave %v", err)
	}
}

func TestASpecListsHostsAsARepoSpecDoesWithPathLinesOnTheForge(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  hosts:",
		"    - api.osv.dev", `    - api.github.com: ["GET /advisories/**"]`, "prompt: p"))
	if err != nil {
		t.Fatal(err)
	}
	advisories, _ := domain.ParseEntry("GET /advisories/**")
	want := []domain.HostAllow{
		{Host: domain.HostPort{Host: "api.osv.dev", Port: domain.DefaultPort}, Allow: domain.DefaultHostAllow()},
		{Host: domain.HostPort{Host: "api.github.com", Port: domain.DefaultPort}, Allow: []domain.Entry{advisories}},
	}
	if !reflect.DeepEqual(got.Hosts, want) || got.Forge != nil {
		t.Fatalf("hosts %+v forge %+v\nwant  %+v and no forge", got.Hosts, got.Forge, want)
	}
}
