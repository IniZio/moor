package domain_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	apiOwn   = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	apiLib   = domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	apiOther = domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
)

func entryTexts(es []domain.Entry) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.String())
	}
	return out
}

func TestEachGrantedWordOpensTheAPIPathsOfItsRowInTheTable(t *testing.T) {
	const read, pulls = "GET /repos/example-org/shop-lib/**", "GET|POST /repos/example-org/shop-lib/pulls"
	for _, c := range []struct {
		name    string
		actions []domain.ForgeAction
		want    []string
	}{
		{"read", []domain.ForgeAction{domain.ForgeRead}, []string{read}},
		{"pull_request reads and opens pull requests", []domain.ForgeAction{domain.ForgePullRequest}, []string{read, pulls}},
		{"comment reads", []domain.ForgeAction{domain.ForgeComment}, []string{read}},
		{"review reads", []domain.ForgeAction{domain.ForgeReview}, []string{read}},
		{"label reads", []domain.ForgeAction{domain.ForgeLabel}, []string{read}},
		{"push is git and opens no API path", []domain.ForgeAction{domain.ForgePush}, []string{}},
		{"a grant of nothing opens nothing", nil, []string{}},
		{"words that open the same path open it once", []domain.ForgeAction{domain.ForgeRead, domain.ForgeComment, domain.ForgeLabel}, []string{read}},
		{"push beside read opens what read does", []domain.ForgeAction{domain.ForgePush, domain.ForgeRead}, []string{read}},
		{"push, read and pull_request", []domain.ForgeAction{domain.ForgePush, domain.ForgeRead, domain.ForgePullRequest}, []string{read, pulls}},
	} {
		if got := entryTexts(domain.APIEntries(apiLib, c.actions)); !slices.Equal(got, c.want) {
			t.Errorf("%s: opens %q, want %q", c.name, got, c.want)
		}
	}
}

// One table serves every repository: what a word opens on the task's own repository is what it opens on another,
// with the repository's name in place of the other's.
func TestTheTableOpensTheSamePathsOnTheOwnRepositoryAndAnother(t *testing.T) {
	all := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest, domain.ForgeComment, domain.ForgeReview, domain.ForgeLabel}
	own := strings.Join(entryTexts(domain.APIEntries(apiOwn, all)), "\n")
	other := strings.ReplaceAll(strings.Join(entryTexts(domain.APIEntries(apiOther, all)), "\n"), string(apiOther.Path), string(apiOwn.Path))
	if own == "" || own != other {
		t.Errorf("own repository opens:\n%s\nanother, renamed:\n%s\nwant the same non-empty paths", own, other)
	}
}

func TestAPIGrantsAreTheGrantedRepositoriesSettingsListsAndNoOther(t *testing.T) {
	task := domain.Task{Repo: apiOwn, Repos: []domain.TaskRepo{
		{Repo: apiOwn, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		{Repo: apiLib, Actions: []domain.ForgeAction{domain.ForgeRead}},
		{Repo: apiOther},
		{Repo: domain.Repo{Host: "github.com", Path: "example-org/not-listed"}, Actions: []domain.ForgeAction{domain.ForgeRead}},
	}}
	installed := []domain.Repo{apiOwn, {Host: "github.com", Path: "Example-Org/Shop-Lib"}, apiOther}
	got := task.APIGrants(installed)
	if len(got) != 2 || got[0].Repo != apiOwn || got[1].Repo != apiLib || !slices.Equal(got[1].Actions, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("API grants %+v, want the own repository and shop-lib: ui-kit has no action and not-listed is not in Settings", got)
	}
	if none := task.APIGrants(nil); len(none) != 0 {
		t.Errorf("with no repository listed the grants are %+v, want none", none)
	}
}
