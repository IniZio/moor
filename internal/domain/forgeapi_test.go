package domain_test

import (
	"errors"
	"slices"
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

func TestAPIGrantsAreTheGrantedRepositoriesSettingsListsAndNoOther(t *testing.T) {
	task := domain.Task{Repo: apiOwn, Repos: []domain.TaskRepo{
		{Repo: apiOwn, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		{Repo: apiLib, Actions: []domain.ForgeAction{domain.ForgeRead}},
		{Repo: apiOther},
		{Repo: domain.Repo{Host: "github.com", Path: "example-org/not-listed"}, Actions: []domain.ForgeAction{domain.ForgeRead}},
	}}
	installed := []domain.Repo{apiOwn, {Host: "github.com", Path: "Example-Org/Shop-Lib"}, apiOther}
	got, err := task.APIGrants(domain.ReadSet{}, func() ([]domain.Repo, error) { return installed, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Repo != apiLib || !slices.Equal(got[0].Actions, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("API grants %+v, want shop-lib alone: the own repository goes by Settings, ui-kit has no action and not-listed is not in Settings", got)
	}
	if none, _ := task.APIGrants(domain.ReadSet{}, func() ([]domain.Repo, error) { return nil, nil }); len(none) != 0 {
		t.Errorf("with no repository listed the grants are %+v, want none", none)
	}
}

// A policy read lists the App's installations only for a task that grants another repository an action, so a task
// that grants none reads its policy while GitHub cannot list them.
func TestAPIGrantsListTheInstallationsOnlyWhenAnotherRepositoryIsGranted(t *testing.T) {
	failing := func() ([]domain.Repo, error) { return nil, errors.New("list the App's installations: 404") }
	ownOnly := domain.Task{Repo: apiOwn, Repos: []domain.TaskRepo{{Repo: apiOwn, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: apiOther}}}
	if got, err := ownOnly.APIGrants(domain.ReadSet{}, failing); err != nil || len(got) != 0 {
		t.Errorf("a task granting only its own repository: %+v, %v; want none and no error", got, err)
	}
	other := domain.Task{Repo: apiOwn, Repos: []domain.TaskRepo{{Repo: apiLib, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	if _, err := other.APIGrants(domain.ReadSet{}, failing); err == nil {
		t.Error("a task granting another repository read no error from a list that failed")
	}
}
