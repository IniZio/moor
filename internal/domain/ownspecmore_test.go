package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnOwnSpecGivesMoreForAnyKeyButItsPrompts(t *testing.T) {
	t.Parallel()
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	read, push := domain.ForgeRead, domain.ForgePush
	task := domain.Task{Repo: repo, Repos: []domain.TaskRepo{{Repo: repo, Actions: []domain.ForgeAction{read}}}}
	was := domain.OwnSpec{Name: "p", Prompt: "Look", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{read}}}}
	for name, c := range map[string]struct {
		now  func(domain.OwnSpec) domain.OwnSpec
		more bool
	}{
		"prompt and review prompt": {func(s domain.OwnSpec) domain.OwnSpec {
			s.Prompt, s.ReviewPrompt = "Look twice", "Check"
			return s
		}, false},
		"An own spec change of the model waits for a person":   {func(s domain.OwnSpec) domain.OwnSpec { s.Model = "m"; return s }, true},
		"An own spec change of the harness waits for a person": {func(s domain.OwnSpec) domain.OwnSpec { s.Harness = "h"; return s }, true},
		"a dropped grant": {func(s domain.OwnSpec) domain.OwnSpec { s.Forge = nil; return s }, false},
		"an added push": {func(s domain.OwnSpec) domain.OwnSpec {
			s.Forge = []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{read, push}}}
			return s
		}, true},
		"a task it may start": {func(s domain.OwnSpec) domain.OwnSpec { s.Tasks = []domain.SpecName{"audit"}; return s }, true},
		"its name":            {func(s domain.OwnSpec) domain.OwnSpec { s.Name = "q"; return s }, true},
	} {
		if got := task.OwnSpecMore(was, c.now(was)); got != c.more {
			t.Errorf("%s: more %v, want %v", name, got, c.more)
		}
	}
}
