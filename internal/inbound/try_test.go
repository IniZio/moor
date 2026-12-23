package inbound_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

var (
	shop = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/shop-web"}
	lib  = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/shop-lib"}
)

// world is a portal whose pull request head and live spec version move whenever a task starts.
type world struct {
	head    int
	live    int
	texts   map[int]string
	started []task.EventInput
	// forge is what the specs grant, and tips what each repository's default branch holds, which moves after each read.
	forge []domain.ForgeGrant
	tips  map[domain.Repo]domain.Commit
	asked []domain.Repo
	err   error
}

func (w *world) DefaultBranch(context.Context, domain.Repo) (string, error) { return "main", nil }

func (w *world) DefaultCommit(_ context.Context, repo domain.Repo) (domain.Commit, error) {
	w.asked = append(w.asked, repo)
	tip := w.tips[repo]
	for r := range w.tips {
		w.tips[r] += "+"
	}
	return tip, w.err
}

func (w *world) TaskSpecs(context.Context) ([]domain.SpecFile, error) {
	spec, _ := w.Check(w.texts[w.live])
	return []domain.SpecFile{{File: "tasks/evidence.yaml", Spec: spec, Commit: "home1", Version: w.live}}, nil
}

func (w *world) VersionText(_ context.Context, _ string, n int) (string, error) {
	text, ok := w.texts[n]
	if !ok {
		return "", domain.ErrNotFound
	}
	return text, nil
}

func (w *world) Check(text string) (domain.TaskSpec, error) {
	return domain.TaskSpec{Name: "PR evidence", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: text, Forge: w.forge}, nil
}

func (w *world) Occurrence(_ context.Context, _ string) (domain.Occurrence, error) {
	commit := domain.Commit("head" + string(rune('0'+w.head)))
	return domain.Occurrence{
		Incoming: domain.Incoming{Source: "github", Repo: shop, Payload: []byte("{}")},
		Event:    domain.Event{Source: "github", Group: "pr-90", Rev: domain.Revision(commit)},
		Ref:      "refs/pull/90/head", Commit: commit,
	}, nil
}

func (w *world) Allowed(context.Context) ([]domain.Repo, error) { return []domain.Repo{shop}, nil }

func (w *world) NextTaskID(context.Context) (domain.TaskID, error) {
	return domain.TaskID(string(rune('1' + len(w.started)))), nil
}

func (w *world) StartByEvent(_ context.Context, in task.EventInput) (task.Outcome, error) {
	w.started = append(w.started, in)
	w.head++
	w.live++
	w.texts[w.live] = "a newer prompt"
	return task.Outcome{Task: domain.Task{ID: in.ID}}, nil
}

func (w *world) AddTry(context.Context, domain.HomeTry) (domain.TryID, error) { return 1, nil }

func (w *world) TryByKey(context.Context, domain.Person, string) (domain.HomeTry, error) {
	return domain.HomeTry{}, domain.ErrNotFound
}

func TestASpecTrysArmsStartOnOneReadOfTheWorld(t *testing.T) {
	w := &world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{"https://github.com/example-org/shop-web/pull/90"}, Change: domain.SpecVersions{Version: 1}, N: 1}
	if _, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	cand, base := w.started[0], w.started[1]
	if cand.Prompt != "the old prompt" || base.Prompt != "the live prompt" || base.SpecVersion != 2 {
		t.Errorf("the arms ran %q and %q at v%d, want v1 against the v2 live when the Try started", cand.Prompt, base.Prompt, base.SpecVersion)
	}
	if cand.Commit != base.Commit || cand.Ref != base.Ref || cand.Repo != base.Repo || cand.HomeCommit != base.HomeCommit {
		t.Errorf("the arms checked out %s %s %s at home %s and %s %s %s at home %s",
			cand.Repo, cand.Ref, cand.Commit, cand.HomeCommit, base.Repo, base.Ref, base.Commit, base.HomeCommit)
	}
}

func TestEachTaskATryStartsHoldsItsOwnIdAsItsArmRun(t *testing.T) {
	w := &world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{"https://github.com/example-org/shop-web/pull/90"}, Change: domain.SpecVersions{Version: 1}, N: 1}
	if _, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	for _, started := range w.started {
		if started.ArmRun != started.ID {
			t.Errorf("task %s started with arm run %q, want its own id", started.ID, started.ArmRun)
		}
	}
}

func TestATryWhoseArmNeedsAKeyTheStarterLacksStartsNothing(t *testing.T) {
	w := &world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}}
	lacks := func(_ context.Context, by domain.Person, harness string) error {
		return &domain.MissingKeyError{Agent: "claude", Key: "anthropic"}
	}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, OwnKey: lacks})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{"https://github.com/example-org/shop-web/pull/90"}, Change: domain.SpecVersions{Version: 1}, N: 1}
	var missing *domain.MissingKeyError
	if id, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); id != 0 || !errors.As(err, &missing) {
		t.Fatalf("Try %d, %v; want a refusal naming the key", id, err)
	}
	if len(w.started) != 0 {
		t.Errorf("a refused Try started %d tasks", len(w.started))
	}
}

func readsLib() []domain.ForgeGrant {
	return []domain.ForgeGrant{{Repo: lib, Actions: []domain.ForgeAction{domain.ForgeRead}}}
}

func TestATryReadsADefaultBranchHeadOnceAndStartsBothArmsOnIt(t *testing.T) {
	w := &world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}, forge: readsLib(), tips: map[domain.Repo]domain.Commit{lib: "tip"}}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Branches: w})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{"https://github.com/example-org/shop-web/pull/90"}, Change: domain.SpecVersions{Version: 1}, N: 2}
	if _, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.asked) != 1 {
		t.Errorf("read the heads of %v, want shop-lib's once", w.asked)
	}
	if len(w.started) != 4 {
		t.Fatalf("started %d tasks, want two per arm", len(w.started))
	}
	for i, got := range w.started {
		if got.Heads[lib] != "tip" {
			t.Errorf("task %d reads shop-lib at %q, want the head when the Try was created", i, got.Heads[lib])
		}
	}
}

func TestATryWhoseDefaultBranchHeadCannotBeReadStartsNothing(t *testing.T) {
	w := &world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}, forge: readsLib(), tips: map[domain.Repo]domain.Commit{}, err: errors.New("GitHub answered 502")}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Branches: w})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{"https://github.com/example-org/shop-web/pull/90"}, Change: domain.SpecVersions{Version: 1}, N: 1}
	id, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{})
	var bad *domain.BadTryError
	if !errors.As(err, &bad) || !strings.Contains(bad.Why, "the default branch of github.com/example-org/shop-lib could not be read: GitHub answered 502") {
		t.Errorf("error %v, want the repository and why", err)
	}
	if id != 0 || len(w.started) != 0 {
		t.Errorf("Try %d started %d tasks, want none", id, len(w.started))
	}
}
