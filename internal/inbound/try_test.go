package inbound_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

var shop = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/shop-web"}

// world is a portal whose pull request head and live spec version move whenever a task starts.
type world struct {
	head    int
	live    int
	texts   map[int]string
	started []task.EventInput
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
	return domain.TaskSpec{Name: "PR evidence", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: text}, nil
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
