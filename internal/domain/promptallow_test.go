package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	allowShop = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	allowDocs = domain.Repo{Host: "github.com", Path: "example-org/docs-site"}
)

func readingPrompt() domain.Task {
	return domain.Task{ID: "7", Repo: allowShop, State: domain.Running, Repos: []domain.TaskRepo{{Repo: allowShop, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
}

func TestAllowForPromptsHereIsOfferedOnlyForALivePromptsAddedAccessOnItsOwnRepository(t *testing.T) {
	t.Parallel()
	push := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}
	own := domain.SpecChange{File: domain.OwnSpecFile("7"), Base: 1}
	ended := readingPrompt()
	ended.State = domain.Done
	arm := readingPrompt()
	arm.ArmRun = "7"
	for name, c := range map[string]struct {
		task   domain.Task
		change domain.SpecChange
		grants []domain.ForgeGrant
		want   []domain.ForgeAction
	}{
		"push on its own repository": {readingPrompt(), own, push, []domain.ForgeAction{domain.ForgePush}},
		"a saved task's spec":        {readingPrompt(), domain.SpecChange{File: "tasks/pr-evidence.yaml", Base: 1}, push, nil},
		"another task's own spec":    {readingPrompt(), domain.SpecChange{File: domain.OwnSpecFile("8"), Base: 1}, push, nil},
		"an ended task":              {ended, own, push, nil},
		"a Try arm":                  {arm, own, push, nil},
		"read on another repository": {readingPrompt(), own, append(push, domain.ForgeGrant{Repo: allowDocs, Actions: []domain.ForgeAction{domain.ForgeRead}}), nil},
		"default branch push":        {readingPrompt(), own, []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}, DefaultPaths: []string{"docs/**"}}}, nil},
		"a push rule":                {readingPrompt(), own, []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{{Branches: []string{"main"}}}}}, nil},
		"nothing added":              {readingPrompt(), own, []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}, nil},
	} {
		_, changes, err := c.task.AccessChange(c.grants)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, offered := domain.PromptsAdded(c.task, c.change, changes)
		if offered != (c.want != nil) || !slices.Equal(got, c.want) {
			t.Errorf("%s: offered %v adding %v, want %v", name, offered, got, c.want)
		}
	}
}

func TestPromptsStartWithTheRepositorysAccessAndWhatIsAllowedOnTop(t *testing.T) {
	t.Parallel()
	pushed := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	for name, c := range map[string]struct {
		prompts domain.RepoPrompts
		want    []domain.ForgeAction
	}{
		"none set starts from read": {domain.RepoPrompts{}, pushed},
		"read and push set":         {domain.RepoPrompts{Forge: []domain.ForgeGrant{{Here: true, Actions: pushed}}}, pushed},
		"none on purpose":           {domain.RepoPrompts{Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{}}}}, pushed},
		"pull requests kept": {
			domain.RepoPrompts{Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest}}}},
			[]domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest},
		},
	} {
		if got := c.prompts.With(pushed); !slices.Equal(got, c.want) {
			t.Errorf("%s: prompts start with %v, want %v", name, got, c.want)
		}
	}
}
