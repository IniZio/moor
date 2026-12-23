package inbound_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// startWorld is a portal with two saved tasks: Regression check, which lists Project map, and Project map.
type startWorld struct {
	listed []domain.SpecName
	// runs reads the text a task runs, nil for the saved task's own list.
	runs func(domain.Task) domain.TaskSpec
	// grants are what Project map grants besides its own repository.
	grants []domain.ForgeGrant
	// home is the repository the home is fetched from, empty for none.
	home    domain.Repo
	started []task.EventInput
	tasks   []domain.Task
	notes   map[domain.TaskID][]string
}

func newStartWorld(listed ...domain.SpecName) *startWorld {
	return &startWorld{listed: listed, notes: map[domain.TaskID][]string{}}
}

func (w *startWorld) TaskSpecs(context.Context) ([]domain.SpecFile, error) {
	check := domain.TaskSpec{Name: "Regression check", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: "Check it.", Tasks: w.listed}
	mapping := domain.TaskSpec{
		Name: "Project map", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "Map of ${{ event.repository.full_name }}.",
		Forge: append([]domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}, w.grants...),
	}
	return []domain.SpecFile{{File: "tasks/check.yaml", Spec: check, Version: 3}, {File: "tasks/map.yaml", Spec: mapping, Version: 2}}, nil
}

func (w *startWorld) RunText(_ context.Context, t domain.Task) (domain.TaskSpec, error) {
	if w.runs != nil {
		return w.runs(t), nil
	}
	return domain.TaskSpec{Name: "Regression check", Tasks: w.listed}, nil
}

func (w *startWorld) Allowed(context.Context) ([]domain.Repo, error) {
	if w.home.Complete() {
		return []domain.Repo{shop, w.home}, nil
	}
	return []domain.Repo{shop}, nil
}

func (w *startWorld) DefaultBranch(context.Context, domain.Repo) (string, error) { return "main", nil }

func (w *startWorld) DefaultCommit(context.Context, domain.Repo) (domain.Commit, error) {
	return "", nil
}

func (w *startWorld) NextTaskID(context.Context) (domain.TaskID, error) {
	return domain.TaskID(fmt.Sprint(100 + len(w.started))), nil
}

func (w *startWorld) StartByEvent(_ context.Context, in task.EventInput) (task.Outcome, error) {
	w.started = append(w.started, in)
	ev := in.Event
	if in.ArmRun != "" {
		ev.Group = ev.Group.ForTry(in.ArmRun)
	}
	t := domain.Task{ID: in.ID, Repo: in.Repo, Prompt: in.Prompt, Spec: &in.Spec, Event: &ev, State: domain.Queued, ArmRun: in.ArmRun}
	w.tasks = append(w.tasks, t)
	return task.Outcome{Task: t}, nil
}

func (w *startWorld) StartedBy(_ context.Context, parent domain.TaskID) ([]domain.Task, error) {
	var out []domain.Task
	for _, t := range w.tasks {
		if id, ok := t.StartedByTask(); ok && id == parent {
			out = append(out, t)
		}
	}
	return out, nil
}

func (w *startWorld) LiveInGroup(_ context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error) {
	var out []domain.Task
	for _, t := range w.tasks {
		if k, ok := t.Key(); ok && k.Repo == repo && k.Spec == spec && k.Source == source && k.Group == group && t.State.Live() {
			out = append(out, t)
		}
	}
	return out, nil
}

func (w *startWorld) Note(_ context.Context, id domain.TaskID, text string) error {
	w.notes[id] = append(w.notes[id], text)
	return nil
}

// caller is the run of Regression check, task 41, on shop-web.
func caller() domain.Task {
	return domain.Task{ID: "41", Repo: shop, State: domain.Running, Spec: &domain.Spec{Name: "Regression check", File: "tasks/check.yaml"}}
}

func (w *startWorld) start(from domain.Task, name, input string) (domain.StartedTask, error) {
	svc := inbound.New(inbound.Deps{Specs: w, Allowed: w, Numbers: w, Tasks: w, Branches: w, Callers: w, RunText: w.RunText, HomeRepo: w.home})
	got, err := svc.StartForTask(context.Background(), from, name, input, nil)
	if err != nil {
		return got, fmt.Errorf("start %q: %w", name, err)
	}
	return got, nil
}

func TestATaskStartsAListedSavedTaskOnItsOwnRepositoryUnderTheSavedTasksGrants(t *testing.T) {
	w := newStartWorld("Project map")
	got, err := w.start(caller(), "Project map", "the checkout flow has no map")
	if err != nil || got.Running || got.Task.ID != "100" || len(w.started) != 1 {
		t.Fatalf("got %+v, %v, started %d", got, err, len(w.started))
	}
	in := w.started[0]
	var c domain.TaskStartContext
	if err := json.Unmarshal(in.Event.Context, &c); err != nil {
		t.Fatal(err)
	}
	switch {
	case in.Repo != shop || in.Spec.Name != "Project map" || in.Spec.File != "tasks/map.yaml" || in.SpecVersion != 2:
		t.Errorf("started %s on %s from %+v v%d, want Project map v2 on shop-web", in.Spec.Name, in.Repo, in.Spec, in.SpecVersion)
	case in.Event.Source != domain.TaskSource || in.Event.Group != domain.TaskStartGroup("the checkout flow has no map"):
		t.Errorf("event %s/%s, want the task source keyed by the input's digest", in.Event.Source, in.Event.Group)
	case c.Parent != "41" || c.Saved != "Project map" || c.Input != "the checkout flow has no map":
		t.Errorf("context %+v, want the starting task, the saved task and the input", c)
	case in.Prompt != "Map of example-org/shop-web.\n\nthe checkout flow has no map":
		t.Errorf("prompt %q, want the saved task's prompt, a blank line and the input", in.Prompt)
	case len(in.Forge) != 1 || len(in.Forge[0].Actions) != 2 || in.By != "" || in.TokenOwner != "" || in.CancelInProgress:
		t.Errorf("forge %+v by %q owner %q, want the saved task's own grants and nobody's name", in.Forge, in.By, in.TokenOwner)
	}
}

func TestAStartedTaskReadsAsStartedByATaskAndTheStartingTaskNotesIt(t *testing.T) {
	w := newStartWorld("Project map")
	if _, err := w.start(caller(), "Project map", "x"); err != nil {
		t.Fatal(err)
	}
	if id, ok := (domain.Task{Event: &w.started[0].Event}).StartedByTask(); !ok || id != "41" {
		t.Errorf("the started task reads as started by %q, %v", id, ok)
	}
	if notes := w.notes["41"]; len(notes) != 1 || !strings.Contains(notes[0], domain.PhaseTaskStarted) || !strings.Contains(notes[0], "100") {
		t.Errorf("notes of the starting task %q, want one that says it started task 100", notes)
	}
}

func TestARefusedStartNotesTheNameItAskedForApartFromTheReason(t *testing.T) {
	w := newStartWorld("Project map")
	if _, err := w.start(caller(), "Regression check", "x"); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	notes := w.notes["41"]
	if len(notes) != 1 {
		t.Fatalf("notes %q, want one", notes)
	}
	phase, detail := domain.NotePhase(notes[0])
	name, reason := domain.ReadRefusedStart(detail)
	if phase != domain.PhaseTaskRefused || name != "Regression check" || !strings.Contains(reason, "does not list") {
		t.Errorf("note %q reads as %q: name %q, reason %q, want the asked name and the reason apart", notes[0], phase, name, reason)
	}
}

func TestAStartRefusesWhatTheSavedTaskDoesNotList(t *testing.T) {
	for name, c := range map[string]struct {
		world *startWorld
		from  func() domain.Task
		name  string
		want  string
	}{
		"a name it does not list":      {newStartWorld("Project map"), caller, "Regression check", "does not list"},
		"a saved task that lists none": {newStartWorld(), caller, "Project map", "lists no task"},
		"a task with no saved task": {newStartWorld("Project map"), func() domain.Task {
			t := caller()
			t.Spec = nil
			return t
		}, "Project map", "no saved task"},
	} {
		_, err := c.world.start(c.from(), c.name, "x")
		if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a refusal that says %q", name, err, c.want)
		}
		if len(c.world.started) != 0 {
			t.Errorf("%s: started %d tasks", name, len(c.world.started))
		}
		if notes := c.world.notes["41"]; len(notes) != 1 || !strings.Contains(notes[0], domain.PhaseTaskRefused) {
			t.Errorf("%s: notes %q, want the refusal as one note of the calling task", name, notes)
		}
	}
}

func TestATaskThatATaskStartedStartsNothing(t *testing.T) {
	w := newStartWorld("Project map")
	ctx, _ := json.Marshal(domain.TaskStartContext{Parent: "12", Saved: "Regression check"})
	from := caller()
	from.Event = &domain.Event{Source: domain.TaskSource, Group: "g", Rev: "r", Context: ctx}
	_, err := w.start(from, "Project map", "x")
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "started by a task") || len(w.started) != 0 {
		t.Errorf("err = %v, started %d, want a refusal that it was started by a task", err, len(w.started))
	}
	if len(w.notes["41"]) != 1 {
		t.Errorf("notes %q, want the refusal noted", w.notes["41"])
	}
}

func TestARunStartsAtMostThreeTasks(t *testing.T) {
	w := newStartWorld("Project map")
	for i := range 3 {
		if _, err := w.start(caller(), "Project map", fmt.Sprint("need ", i)); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	_, err := w.start(caller(), "Project map", "need 3")
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "3 tasks") || len(w.started) != 3 {
		t.Errorf("err = %v, started %d, want a refusal at the 4th start", err, len(w.started))
	}
	if notes := w.notes["41"]; len(notes) != 4 || !strings.Contains(notes[3], domain.PhaseTaskRefused) {
		t.Errorf("notes %q, want three starts and the refusal", notes)
	}
}

func TestTheSameSavedTaskRepositoryAndInputWhileOneRunsReturnsItAndCountsNoStart(t *testing.T) {
	w := newStartWorld("Project map")
	first, err := w.start(caller(), "Project map", "need A")
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		again, err := w.start(caller(), "Project map", " need A\n")
		if err != nil || !again.Running || again.Task.ID != first.Task.ID {
			t.Fatalf("again = %+v, %v, want task %s running", again, err, first.Task.ID)
		}
	}
	if len(w.started) != 1 || len(w.notes["41"]) != 1 {
		t.Errorf("started %d tasks and %d notes, want one of each", len(w.started), len(w.notes["41"]))
	}
}

func TestARepeatOfARunningStartCountsNoStartAndAnswersAtTheLimit(t *testing.T) {
	w := newStartWorld("Project map")
	if _, err := w.start(caller(), "Project map", "need A"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := w.start(caller(), "Project map", fmt.Sprint("other ", i)); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if again, err := w.start(caller(), "Project map", "need A"); err != nil || !again.Running {
		t.Errorf("a repeat of a running start at the limit: %+v, %v, want the running task", again, err)
	}
}

func TestAnEndedTaskIsNotReturnedForTheSameInput(t *testing.T) {
	w := newStartWorld("Project map")
	if _, err := w.start(caller(), "Project map", "need A"); err != nil {
		t.Fatal(err)
	}
	w.tasks[0].State = domain.Failed
	got, err := w.start(caller(), "Project map", "need A")
	if err != nil || got.Running || len(w.started) != 2 {
		t.Errorf("got %+v, %v, started %d, want a second task after the first ended", got, err, len(w.started))
	}
}

func TestAStartOfASavedTaskThatIsGoneIsRefused(t *testing.T) {
	w := newStartWorld("Project mapp")
	_, err := w.start(caller(), "Project mapp", "x")
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "no saved task") {
		t.Errorf("err = %v, want a refusal that no saved task has the name", err)
	}
}

var (
	other = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/other"}
	fresh = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/fresh"}
)

// armCaller is task 41, which a Try measures as its own arm run, started from a commit of the default branch.
func armCaller() domain.Task {
	t := caller()
	t.ArmRun, t.HomeCommit, t.Commit = t.ID, "home-7", "own-9"
	t.Event = &domain.Event{Source: "github", Group: domain.EventGroup("g").ForTry(t.ID), Rev: "r"}
	t.Repos = []domain.TaskRepo{{Repo: shop}, {Repo: lib, Commit: "lib-3"}, {Repo: other, Commit: "other-5"}}
	return t
}

func readOf(r domain.Repo) domain.ForgeGrant {
	return domain.ForgeGrant{Repo: r, Actions: []domain.ForgeAction{domain.ForgeRead}}
}

func TestATaskThatATryMeasuresStartsATaskThatHoldsItsArmRunItsHomeCommitAndThePinsBothName(t *testing.T) {
	w := newStartWorld("Project map")
	w.grants = []domain.ForgeGrant{readOf(lib), readOf(fresh)}
	if _, err := w.start(armCaller(), "Project map", "x"); err != nil || len(w.started) != 1 {
		t.Fatalf("err = %v, started %d, want one start", err, len(w.started))
	}
	in := w.started[0]
	want := map[domain.Repo]domain.Commit{lib: "lib-3", other: "other-5"}
	switch {
	case in.ArmRun != "41" || in.HomeCommit != "home-7":
		t.Errorf("arm run %q home commit %q, want the caller's: 41 and home-7", in.ArmRun, in.HomeCommit)
	case !reflect.DeepEqual(in.Heads, want):
		t.Errorf("pins %v, want %v: the caller's pin of each repository but its own, for the task service to keep the ones the saved task names", in.Heads, want)
	case in.Commit != "own-9":
		t.Errorf("commit %q, want the caller's pin of its own repository, own-9", in.Commit)
	}
}

func TestATaskThatATryMeasuresPinsItsOwnRepositoryOnlyWhenItIsOnTheDefaultBranch(t *testing.T) {
	for name, c := range map[string]struct {
		ref  string
		want domain.Commit
	}{"on the default branch": {"", "own-9"}, "on a pull request's ref": {"refs/pull/7/head", ""}} {
		w := newStartWorld("Project map")
		from := armCaller()
		from.Ref = c.ref
		if _, err := w.start(from, "Project map", "x"); err != nil || len(w.started) != 1 {
			t.Fatalf("%s: err = %v, started %d", name, err, len(w.started))
		}
		if got := w.started[0].Commit; got != c.want {
			t.Errorf("%s: pin of its own repository %q, want %q", name, got, c.want)
		}
	}
}

func TestATaskOfAnArmJoinsOnlyTheTasksOfItsOwnArm(t *testing.T) {
	w := newStartWorld("Project map")
	arm, err := w.start(armCaller(), "Project map", "need A")
	if err != nil || arm.Running {
		t.Fatalf("arm start = %+v, %v, want a task started", arm, err)
	}
	real, err := w.start(caller(), "Project map", "need A")
	if err != nil || real.Running || real.Task.ID == arm.Task.ID {
		t.Fatalf("real start = %+v, %v, want a task of its own, not %s", real, err, arm.Task.ID)
	}
	if again, err := w.start(armCaller(), "Project map", " need A"); err != nil || !again.Running || again.Task.ID != arm.Task.ID {
		t.Errorf("second arm start = %+v, %v, want the arm's task %s running", again, err, arm.Task.ID)
	}
	if again, err := w.start(caller(), "Project map", "need A"); err != nil || !again.Running || again.Task.ID != real.Task.ID {
		t.Errorf("second real start = %+v, %v, want the real task %s running", again, err, real.Task.ID)
	}
	if len(w.started) != 2 {
		t.Errorf("started %d tasks, want 2", len(w.started))
	}
}

func TestATaskOfAnArmStartsAtMostThreeTasksAndATaskItStartedStartsNone(t *testing.T) {
	w := newStartWorld("Project map")
	for i := range 3 {
		if _, err := w.start(armCaller(), "Project map", fmt.Sprint("need ", i)); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if _, err := w.start(armCaller(), "Project map", "need 3"); !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "3 tasks") || len(w.started) != 3 {
		t.Errorf("4th start: err = %v, started %d, want a refusal at the limit", err, len(w.started))
	}
	child := w.tasks[0]
	child.ArmRun = "41"
	if _, err := w.start(child, "Project map", "deeper"); !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "started by a task") || len(w.started) != 3 {
		t.Errorf("start of a task the arm started: err = %v, started %d, want a refusal that a task started it", err, len(w.started))
	}
}

func TestATaskThatATryMeasuresStartsWhatTheTextItRunsListsAndNotWhatTheLiveTextLists(t *testing.T) {
	text := func(listed ...domain.SpecName) func(domain.Task) domain.TaskSpec {
		return func(domain.Task) domain.TaskSpec { return domain.TaskSpec{Name: "Regression check", Tasks: listed} }
	}
	live := newStartWorld()
	live.runs = text("Project map")
	if _, err := live.start(armCaller(), "Project map", "x"); err != nil || len(live.started) != 1 {
		t.Errorf("a text that lists it: err = %v, started %d, want a start although the live text lists none", err, len(live.started))
	}
	base := newStartWorld("Project map")
	base.runs = text()
	if _, err := base.start(armCaller(), "Project map", "x"); !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "lists no task") || len(base.started) != 0 {
		t.Errorf("a text that lists none: err = %v, started %d, want a refusal although the live text lists it", err, len(base.started))
	}
	if notes := base.notes["41"]; len(notes) != 1 || !strings.Contains(notes[0], domain.PhaseTaskRefused) {
		t.Errorf("notes %q, want the refusal noted", notes)
	}
}
