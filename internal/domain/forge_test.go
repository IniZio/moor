package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAForgeTokenAsksTheAreasItsActionsImply(t *testing.T) {
	r, w := domain.AccessRead, domain.AccessWrite
	for name, c := range map[string]struct {
		actions []domain.ForgeAction
		want    domain.ForgeScope
	}{
		"nothing":               {nil, domain.ForgeScope{}},
		"read":                  {[]domain.ForgeAction{domain.ForgeRead}, domain.ForgeScope{Contents: r, PullRequests: r}},
		"push":                  {[]domain.ForgeAction{domain.ForgePush}, domain.ForgeScope{Contents: w, PullRequests: r}},
		"push and pull request": {[]domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}, domain.ForgeScope{Contents: w, PullRequests: w}},
		"comment":               {[]domain.ForgeAction{domain.ForgeComment}, domain.ForgeScope{Contents: r, PullRequests: w}},
		"review":                {[]domain.ForgeAction{domain.ForgeReview}, domain.ForgeScope{Contents: r, PullRequests: w}},
		"label":                 {[]domain.ForgeAction{domain.ForgeLabel}, domain.ForgeScope{Contents: r, PullRequests: w}},
	} {
		if got := domain.ScopeOf(c.actions); got != c.want {
			t.Errorf("%s: scope %+v, want %+v", name, got, c.want)
		}
	}
}

func TestATaskAsksItsSpecsForgeScopeAndATryAsksItAtReadLevel(t *testing.T) {
	r, w := domain.AccessRead, domain.AccessWrite
	plain := domain.Task{ID: "1"}
	spec := domain.Task{ID: "2", Spec: &domain.Spec{Name: "audit", File: "tasks/audit.yaml"}, Event: &domain.Event{Group: "g"}}
	none := spec
	writes := spec
	writes.Forge = []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}
	try := writes
	try.Event = &domain.Event{Group: domain.EventGroup("g").ForTry("9")}
	for name, c := range map[string]struct {
		task domain.Task
		want domain.ForgeScope
	}{
		"a free prompt reads":              {plain, domain.ForgeScope{Contents: r, PullRequests: r}},
		"a spec that declares nothing":     {none, domain.ForgeScope{}},
		"a spec that pushes and opens":     {writes, domain.ForgeScope{Contents: w, PullRequests: w}},
		"a Try of it reads the same areas": {try, domain.ForgeScope{Contents: r, PullRequests: r}},
	} {
		if got := c.task.ForgeScope(); got != c.want {
			t.Errorf("%s: scope %+v, want %+v", name, got, c.want)
		}
	}
	if !none.ForgeScope().None() || plain.ForgeScope().None() {
		t.Error("None is wrong")
	}
}

func TestASpecRefusesAnUnknownRepeatedOrUnbackedForgeAction(t *testing.T) {
	base := domain.TaskSpec{Name: "a", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "p"}
	for name, forge := range map[string][]domain.ForgeAction{
		"unknown":                   {"merge"},
		"repeated":                  {domain.ForgePush, domain.ForgePush},
		"pull_request without push": {domain.ForgePullRequest},
	} {
		s := base
		s.Forge = forge
		if err := s.Validate(); !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("%s: %v", name, err)
		}
	}
	base.Forge = []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest, domain.ForgeComment, domain.ForgeReview, domain.ForgeLabel}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
}
