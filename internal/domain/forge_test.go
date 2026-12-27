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
		if got := c.task.ForgeScope(domain.Repo{}, domain.ReadSet{}); got != c.want {
			t.Errorf("%s: scope %+v, want %+v", name, got, c.want)
		}
	}
	if !none.ForgeScope(domain.Repo{}, domain.ReadSet{}).None() || reads.ForgeScope(domain.Repo{}, domain.ReadSet{}).None() {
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
		if got := domain.ForgeRefusal(c.repo, c.spec, "git clone", "https://github.com/"+path+".git", false); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, want)
		}
	}
}

// A task that holds access on its own repository reads another one once that repository's settings list it under
// read, so the refusal of a repository in neither place leads with that list and names permissions.forge for push.
func TestAForgeRefusalOfARepositoryTheReadListWouldReachLeadsWithTheRepositorySettings(t *testing.T) {
	web := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-web-app"}
	api := domain.Repo{Host: "github.com", Path: "oursky/rgmboss-api-app"}
	read := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	saved := domain.Task{ID: "t1", Repo: web, Spec: &domain.Spec{Name: "Project map", File: "tasks/project-map.yaml"}, Repos: []domain.TaskRepo{{Repo: web, Actions: read}}}
	blind := saved
	blind.Repos = []domain.TaskRepo{{Repo: web}}
	if !saved.ReadListReaches(api) || saved.ReadListReaches(web) || blind.ReadListReaches(api) {
		t.Fatalf("ReadListReaches: another repository %v, its own %v, with no access on its own %v", saved.ReadListReaches(api), saved.ReadListReaches(web), blind.ReadListReaches(api))
	}
	want := "moor refused forge_clone github.com/oursky/rgmboss-api-app\n" +
		"repository github.com/oursky/rgmboss-api-app: neither the repository settings nor the saved task Project map give GitHub access on oursky/rgmboss-api-app, so it cannot read oursky/rgmboss-api-app\n" +
		"Narrowest line: read: [github.com/oursky/rgmboss-api-app] in the repository settings\n" +
		"Propose it with the propose tool: call it with no arguments to read the repository settings, then again with why, target repo_spec and edits that set read to its whole new list. " +
		"For push on oursky/rgmboss-api-app, propose permissions.forge: {oursky/rgmboss-api-app: [read, push]} with target task_spec instead. List every refusal in this task: the refused tool\n"
	if got := domain.ForgeRefusal(api, saved.SpecRef(), "forge_clone", api.String(), saved.ReadListReaches(api)); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got, ok := domain.ForgeRefusalIn(strings.ReplaceAll(want, "\n", "\nremote: ")); !ok || got+"\n" != want {
		t.Errorf("the four lines read back as %q (%v)", got, ok)
	}
}
