package inbound_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// runWorld is a portal with one saved task, and the pull request links and repositories a Run can read.
type runWorld struct {
	spec    domain.TaskSpec
	started []task.EventInput
}

func (w *runWorld) TaskSpecs(context.Context) ([]domain.SpecFile, error) {
	return []domain.SpecFile{{File: "tasks/regression.yaml", Spec: w.spec, Version: 1}}, nil
}

func (w *runWorld) Allowed(context.Context) ([]domain.Repo, error) { return []domain.Repo{shop}, nil }

func (w *runWorld) DefaultBranch(context.Context, domain.Repo) (string, error) { return "main", nil }

func (w *runWorld) DefaultCommit(context.Context, domain.Repo) (domain.Commit, error) { return "", nil }

// Occurrence reads a pull request link of shop-web as the GitHub adapter does, and refuses any other text as it does.
func (w *runWorld) Occurrence(_ context.Context, link string) (domain.Occurrence, error) {
	if !strings.HasPrefix(link, "https://github.com/example-org/shop-web/pull/") {
		return domain.Occurrence{}, fmt.Errorf("%w: not a pull request link", domain.ErrBadLink)
	}
	return domain.Occurrence{
		Incoming: domain.Incoming{Source: "github", Name: domain.EventWorkflowDispatch, Repo: shop, Payload: []byte(`{"pull_request":{"html_url":"` + link + `"}}`)},
		Event:    domain.Event{Source: "github", Group: "pr-90", Rev: "head1"},
		Ref:      "refs/pull/90/head", Commit: "head1",
	}, nil
}

func (w *runWorld) NextTaskID(context.Context) (domain.TaskID, error) {
	return domain.TaskID(fmt.Sprint(len(w.started) + 1)), nil
}

func (w *runWorld) StartByEvent(_ context.Context, in task.EventInput) (task.Outcome, error) {
	w.started = append(w.started, in)
	return task.Outcome{Task: domain.Task{ID: in.ID}}, nil
}

const regressionPrompt = "Pull request: ${{ event.pull_request.html_url || 'none' }}\nRepository: ${{ event.repository.full_name }}"

func (w *runWorld) run(input string) (task.Outcome, error) {
	svc := inbound.New(inbound.Deps{Specs: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Branches: w})
	out, err := svc.Run(context.Background(), string(w.spec.Name), input, "Ken", domain.Sight{})
	if err != nil {
		return out, fmt.Errorf("run %q: %w", input, err)
	}
	return out, nil
}

func regressionSpec(on domain.On) domain.TaskSpec {
	return domain.TaskSpec{Name: "Regression check", On: on, Prompt: regressionPrompt}
}

func TestATaskStartedFromASavedTaskWithBoxesTwoIsStartedWithBoxesTwo(t *testing.T) {
	spec := regressionSpec(domain.On{WorkflowDispatch: &domain.DispatchOn{}})
	spec.Boxes = 2
	w := &runWorld{spec: spec}
	if _, err := w.run("example-org/shop-web"); err != nil || len(w.started) != 1 || w.started[0].Boxes != 2 {
		t.Fatalf("started %+v, %v, want one start with Boxes 2", w.started, err)
	}
}

func TestAPlainRunStartsATaskWithNoArmRun(t *testing.T) {
	w := &runWorld{spec: regressionSpec(domain.On{WorkflowDispatch: &domain.DispatchOn{}})}
	if _, err := w.run("example-org/shop-web"); err != nil || len(w.started) != 1 || w.started[0].ArmRun != "" {
		t.Fatalf("started %+v, %v, want one start with no arm run", w.started, err)
	}
}

func TestAByHandRunOfAPullRequestTaskOnARepositoryStartsOnItsDefaultBranch(t *testing.T) {
	for _, input := range []string{"example-org/shop-web", "https://github.com/example-org/shop-web", "github.com/example-org/shop-web"} {
		w := &runWorld{spec: regressionSpec(domain.On{PullRequest: &domain.PullRequestOn{}, WorkflowDispatch: &domain.DispatchOn{}})}
		_, err := w.run(input)
		if err != nil || len(w.started) != 1 {
			t.Errorf("%q: %v, started %d tasks", input, err, len(w.started))
			continue
		}
		got := w.started[0]
		want := "Pull request: none\nRepository: example-org/shop-web"
		if got.Repo != shop || got.Ref != "" || got.Commit != "" || got.Prompt != want || got.Event.Source != inbound.Source {
			t.Errorf("%q: task on %s ref %q commit %q source %q prompt %q, want the default branch, the portal's event and %q",
				input, got.Repo, got.Ref, got.Commit, got.Event.Source, got.Prompt, want)
		}
	}
}

func TestAByHandRunOfAPullRequestTaskOnAPullRequestLinkStartsAsToday(t *testing.T) {
	w := &runWorld{spec: regressionSpec(domain.On{PullRequest: &domain.PullRequestOn{}, WorkflowDispatch: &domain.DispatchOn{}})}
	w.spec.Prompt = "Pull request: ${{ event.pull_request.html_url || 'none' }}"
	link := "https://github.com/example-org/shop-web/pull/90"
	if _, err := w.run(link); err != nil {
		t.Fatal(err)
	}
	got := w.started[0]
	if got.Ref != "refs/pull/90/head" || got.Commit != "head1" || got.Prompt != "Pull request: "+link {
		t.Errorf("task ref %q commit %q prompt %q, want the pull request's", got.Ref, got.Commit, got.Prompt)
	}
}

func TestAByHandRunOnARepositoryOfATaskWhosePromptNeedsAPullRequestAsksForALink(t *testing.T) {
	w := &runWorld{spec: regressionSpec(domain.On{PullRequest: &domain.PullRequestOn{}, WorkflowDispatch: &domain.DispatchOn{}})}
	w.spec.Prompt = "Pull request: ${{ event.pull_request.html_url }}"
	_, err := w.run("example-org/shop-web")
	if !errors.Is(err, domain.ErrBadLink) || errors.Is(err, domain.ErrBadRunInput) {
		t.Errorf("err = %v, want ErrBadLink only", err)
	}
	if len(w.started) != 0 {
		t.Errorf("a refused Run started %d tasks", len(w.started))
	}
}

func TestAByHandRunOfAPullRequestTaskWithNeitherFormIsRefusedNamingBoth(t *testing.T) {
	w := &runWorld{spec: regressionSpec(domain.On{PullRequest: &domain.PullRequestOn{}, WorkflowDispatch: &domain.DispatchOn{}})}
	_, err := w.run("nonsense")
	if !errors.Is(err, domain.ErrBadRunInput) {
		t.Fatalf("err = %v, want ErrBadRunInput", err)
	}
	if len(w.started) != 0 {
		t.Errorf("a refused Run started %d tasks", len(w.started))
	}
}

func TestAByHandRunOfATaskWithOnlyAPullRequestEventKeepsAskingForALink(t *testing.T) {
	w := &runWorld{spec: regressionSpec(domain.On{PullRequest: &domain.PullRequestOn{}})}
	for _, input := range []string{"example-org/shop-web", "nonsense"} {
		if _, err := w.run(input); !errors.Is(err, domain.ErrBadLink) || errors.Is(err, domain.ErrBadRunInput) {
			t.Errorf("%q: err = %v, want ErrBadLink only", input, err)
		}
	}
	if len(w.started) != 0 {
		t.Errorf("started %d tasks", len(w.started))
	}
}
