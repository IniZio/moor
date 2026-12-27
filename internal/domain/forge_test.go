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
		"read":                  {[]domain.ForgeAction{domain.ForgeRead}, domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r}},
		"push":                  {[]domain.ForgeAction{domain.ForgePush}, domain.ForgeScope{Contents: w, PullRequests: r, Checks: r, Statuses: r}},
		"push and pull request": {[]domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}, domain.ForgeScope{Contents: w, PullRequests: w, Checks: r, Statuses: r}},
		"comment":               {[]domain.ForgeAction{domain.ForgeComment}, domain.ForgeScope{Contents: r, PullRequests: w, Checks: r, Statuses: r}},
		"review":                {[]domain.ForgeAction{domain.ForgeReview}, domain.ForgeScope{Contents: r, PullRequests: w, Checks: r, Statuses: r}},
		"label":                 {[]domain.ForgeAction{domain.ForgeLabel}, domain.ForgeScope{Contents: r, PullRequests: w, Checks: r, Statuses: r}},
	} {
		if got := domain.ScopeOf(c.actions); got != c.want {
			t.Errorf("%s: scope %+v, want %+v", name, got, c.want)
		}
	}
}

func TestATaskAsksItsSpecsForgeScopeAndATryAsksItAtReadLevel(t *testing.T) {
	r, w := domain.AccessRead, domain.AccessWrite
	plain := domain.Task{ID: "1"}
	reads := domain.Task{ID: "3", Repos: []domain.TaskRepo{{Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	spec := domain.Task{ID: "2", Spec: &domain.Spec{Name: "audit", File: "tasks/audit.yaml"}, Event: &domain.Event{Group: "g"}}
	none := spec
	writes := spec
	writes.Repos = []domain.TaskRepo{{Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}
	try := writes
	try.Event, try.ArmRun = &domain.Event{Group: domain.EventGroup("g").ForTry("9")}, "9"
	armed := writes
	armed.ArmRun = "9"
	for name, c := range map[string]struct {
		task domain.Task
		want domain.ForgeScope
	}{
		"a free prompt asks nothing":       {plain, domain.ForgeScope{}},
		"a free prompt given read reads":   {reads, domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r}},
		"a spec that declares nothing":     {none, domain.ForgeScope{}},
		"a spec that pushes and opens":     {writes, domain.ForgeScope{Contents: w, PullRequests: w, Checks: r, Statuses: r}},
		"a Try of it reads the same areas": {try, domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r}},
		"an arm run reads with any group":  {armed, domain.ForgeScope{Contents: r, PullRequests: r, Checks: r, Statuses: r}},
	} {
		if got := c.task.ForgeScope(domain.Repo{}); got != c.want {
			t.Errorf("%s: scope %+v, want %+v", name, got, c.want)
		}
	}
	if !none.ForgeScope(domain.Repo{}).None() || reads.ForgeScope(domain.Repo{}).None() {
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
		s.Forge = []domain.ForgeGrant{{Here: true, Actions: forge}}
		if err := s.Validate(); !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("%s: %v", name, err)
		}
	}
	base.Forge = []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest, domain.ForgeComment, domain.ForgeReview, domain.ForgeLabel}}}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAForgeRefusalNamesTheTasksSpecAndOnlyAnOwnSpecsTaskIsToldToProposeAChangeToIt(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "oursky/wilson-parking"}
	kit := domain.Repo{Host: "github.com", Path: "oursky/ui-kit"}
	own := domain.Task{ID: "t1", Repo: repo}
	saved := domain.Task{ID: "t2", Repo: repo, Spec: &domain.Spec{Name: "pr-evidence", File: "tasks/pr-evidence.yaml"}}
	ownLast := "Propose that line as a change to this task's stored prompt with the propose tool: call it with no arguments to read the stored prompt, then again with why, target task_spec and edits that set that line's key to its whole new value. List every refusal in this task: the refused tool\n"
	savedLast := "Propose it with the propose tool: call it with no arguments to read the saved task, then again with why, target task_spec and edits that set that line's key to its whole new value. List every refusal in this task: the refused tool\n"
	cases := []struct {
		name string
		spec domain.SpecName
		repo domain.Repo
		who  string
		last string
	}{
		{"a task of a saved spec", saved.SpecRef(), repo, "the saved task pr-evidence", savedLast},
		{"a task started from a prompt", own.SpecRef(), repo, "this task", ownLast},
		{"a prompt task on another repository", own.SpecRef(), kit, "this task", ownLast},
		{"a policy from a portal that names no spec", "", repo, "this task", ownLast},
	}
	for _, c := range cases {
		path := string(c.repo.Path)
		want := "moor refused git clone https://github.com/" + path + ".git\n" +
			"repository github.com/" + path + ": " + c.who + " gives no GitHub access on " + path + ", so it cannot read " + path + "\n" +
			"Narrowest line: permissions.forge: {" + path + ": [read]}\n" + c.last
		if got := domain.ForgeRefusal(c.repo, c.spec, "git clone", "https://github.com/"+path+".git"); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, want)
		}
	}
}
