package domain_test

import (
	"errors"
	"strings"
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
	reads := domain.Task{ID: "3", Repos: []domain.TaskRepo{{Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	spec := domain.Task{ID: "2", Spec: &domain.Spec{Name: "audit", File: "tasks/audit.yaml"}, Event: &domain.Event{Group: "g"}}
	none := spec
	writes := spec
	writes.Repos = []domain.TaskRepo{{Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}
	try := writes
	try.Event = &domain.Event{Group: domain.EventGroup("g").ForTry("9")}
	for name, c := range map[string]struct {
		task domain.Task
		want domain.ForgeScope
	}{
		"a free prompt asks nothing":       {plain, domain.ForgeScope{}},
		"a free prompt given read reads":   {reads, domain.ForgeScope{Contents: r, PullRequests: r}},
		"a spec that declares nothing":     {none, domain.ForgeScope{}},
		"a spec that pushes and opens":     {writes, domain.ForgeScope{Contents: w, PullRequests: w}},
		"a Try of it reads the same areas": {try, domain.ForgeScope{Contents: r, PullRequests: r}},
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

func TestAForgeRefusalNamesTheRepositoryTheMissingGrantAndTheNarrowestLine(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "oursky/wilson-parking"}
	got := domain.ForgeRefusal(repo, "pr-evidence", true, "git clone", "https://github.com/oursky/wilson-parking.git")
	want := "moor refused git clone https://github.com/oursky/wilson-parking.git\n" +
		"forge github.com/oursky/wilson-parking: task spec pr-evidence declares no forge permissions on oursky/wilson-parking, so it cannot read oursky/wilson-parking\n" +
		"Narrowest line: task spec permissions.forge: {oursky/wilson-parking: [read]}\n" +
		"Propose it with the propose tool. List every refusal in this task: the refused tool\n"
	if got != want {
		t.Errorf("spec refusal:\n%s\nwant:\n%s", got, want)
	}
	free := domain.ForgeRefusal(repo, "", true, "GET", "https://api.github.com/repos/oursky/wilson-parking")
	if !strings.Contains(free, "this task was started with no forge actions, so it cannot read oursky/wilson-parking") || !strings.Contains(free, "Narrowest line: new task forge: [read]") {
		t.Errorf("free prompt refusal:\n%s", free)
	}
}

func TestAFreePromptsForgeRefusalOfAnotherRepositoryGivesALineAFreePromptCanUse(t *testing.T) {
	kit := domain.Repo{Host: "github.com", Path: "oursky/ui-kit"}
	inReads := domain.ForgeRefusal(kit, "", true, "git clone", "https://github.com/oursky/ui-kit.git")
	if !strings.Contains(inReads, "forge github.com/oursky/ui-kit: this task was started with no forge actions, so it cannot read oursky/ui-kit\n") ||
		!strings.Contains(inReads, "Narrowest line: new task forge: [read]\n") {
		t.Errorf("a read set member's refusal:\n%s", inReads)
	}
	off := domain.ForgeRefusal(kit, "", false, "git clone", "https://github.com/oursky/ui-kit.git")
	want := "moor refused git clone https://github.com/oursky/ui-kit.git\n" +
		"forge github.com/oursky/ui-kit: a free prompt is granted forge actions only on the repository it started on, so it cannot read oursky/ui-kit\n" +
		"Narrowest line: a task spec with permissions.forge: {oursky/ui-kit: [read]}\n" +
		"Propose it with the propose tool. List every refusal in this task: the refused tool\n"
	if off != want {
		t.Errorf("another repository's refusal:\n%s\nwant:\n%s", off, want)
	}
}

func TestAPromptTasksForgeRefusalKeepsTheFreePromptWordingThoughItNamesItsOwnSpec(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "oursky/wilson-parking"}
	own := domain.Task{ID: "t1", Repo: repo}
	saved := domain.Task{ID: "t2", Repo: repo, Spec: &domain.Spec{Name: "pr-evidence", File: "tasks/pr-evidence.yaml"}}
	for _, reach := range []bool{true, false} {
		got := domain.ForgeRefusal(repo, own.SpecRef(), reach, "git clone", "https://github.com/oursky/wilson-parking.git")
		if want := domain.ForgeRefusal(repo, "", reach, "git clone", "https://github.com/oursky/wilson-parking.git"); got != want {
			t.Errorf("reach %v, a prompt task's refusal:\n%s\nwant:\n%s", reach, got, want)
		}
	}
	got := domain.ForgeRefusal(repo, saved.SpecRef(), true, "git clone", "https://github.com/oursky/wilson-parking.git")
	if !strings.Contains(got, "task spec pr-evidence declares no forge permissions on oursky/wilson-parking") {
		t.Errorf("a saved spec's task's refusal:\n%s", got)
	}
}
