package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func pushReading(t *testing.T, g domain.ForgeGrant) []string {
	t.Helper()
	spec := domain.TaskSpec{Name: "a", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "p", Forge: []domain.ForgeGrant{g}}
	var out []string
	for _, r := range (&server{}).specReading(spec) {
		if strings.HasPrefix(r.Label, "May push") {
			out = append(out, readingText(r))
		}
	}
	return out
}

func TestAPushRuleReadsBackAsARowKeyedByTheForgeEntryItIsIn(t *testing.T) {
	os := mustRepo(t, "example-org/os-agent")
	got := pushReading(t, domain.ForgeGrant{Repo: os, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{
		{Branches: []string{"main"}, Paths: []string{"repos/**/project-map/**"}}, {Branches: []string{"docs", "wiki"}},
	}})
	want := []string{"May push to a branch [permissions.forge] | example-org/os-agent (main, only repos/**/project-map/**) | example-org/os-agent (docs, wiki)"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows %q, want %q", got, want)
	}
}

func TestTheOldPushDefaultStillReadsBackUnderItsOwnKey(t *testing.T) {
	os := mustRepo(t, "example-org/os-agent")
	got := pushReading(t, domain.ForgeGrant{Repo: os, Actions: []domain.ForgeAction{domain.ForgePush}, DefaultPaths: []string{"repos/**/project-map/**"}})
	want := []string{"May push to the default branch [permissions.push_default] | example-org/os-agent (only repos/**/project-map/**)"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows %q, want %q", got, want)
	}
}

func TestARuleRowOnTheStartedRepositoryNamesItAsTheGitHubRowDoes(t *testing.T) {
	got := pushReading(t, domain.ForgeGrant{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{{Branches: []string{"main"}}}})
	want := []string{"May push to a branch [permissions.forge] | Its own repository (main)"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows %q, want %q", got, want)
	}
}

func TestTheAccessLineOfASavedTaskSaysItsPushRules(t *testing.T) {
	os := mustRepo(t, "example-org/os-agent")
	spec := domain.TaskSpec{Forge: []domain.ForgeGrant{{Repo: os, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"docs/**"}}}}}}
	short, mayDo := accessOf(spec)
	if short != "read, push to main, only docs/**" || mayDo != "May read the repository and its pull requests, push to main, only docs/**." {
		t.Errorf("access %q, %q", short, mayDo)
	}
}
