package inbound_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

const shopCannotRun = "example-org/ui-kit is a submodule of example-org/shop-web, but the GitHub App is not installed on it. " +
	"Install the App on it, or remove the submodule. A permissions line cannot help."

// refusingShop is an Admit that refuses every task on shop-web, and keeps the repositories it was asked about.
type refusingShop struct{ asked []domain.Repo }

func (r *refusingShop) admit(_ context.Context, repo domain.Repo) error {
	r.asked = append(r.asked, repo)
	if repo == shop {
		return &domain.StartRefusedError{Reason: shopCannotRun}
	}
	return nil
}

// admitWorld is a portal with a pull request task and a nightly one on shop-web, whose events start tasks in a store.
type admitWorld struct {
	*mentionWorld
	n int
}

func (a *admitWorld) InTx(_ context.Context, fn func(inbound.Tx) error) error { return fn(a) }

func (a *admitWorld) NextTaskID(context.Context) (domain.TaskID, error) {
	a.n++
	return domain.TaskID(fmt.Sprint(a.n)), nil
}

func (a *admitWorld) TaskSpecs(context.Context) ([]domain.SpecFile, error) {
	return []domain.SpecFile{
		{File: "tasks/evidence.yaml", Spec: domain.TaskSpec{Name: "PR evidence", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: "Show it."}, Version: 1},
		{File: "tasks/nightly.yaml", Spec: domain.TaskSpec{Name: "Nightly", Repositories: []domain.Repo{shop}, On: domain.On{Schedule: []domain.ScheduleOn{{Cron: "0 6 * * *"}}}, Prompt: "Look."}, Version: 1},
	}, nil
}

func (a *admitWorld) Allowed(context.Context) ([]domain.Repo, error) { return []domain.Repo{shop}, nil }

func (a *admitWorld) Fires(_ domain.ScheduleOn, minute time.Time) (time.Time, bool) {
	return minute, true
}

func newAdmitWorld(t *testing.T, refuse *refusingShop) (*admitWorld, *inbound.Service) {
	t.Helper()
	cfg := task.Config{TimeLimit: time.Hour, KeepWindow: 24 * time.Hour, Admit: refuse.admit}
	a := &admitWorld{mentionWorld: newMentionWorld(t, cfg)}
	return a, inbound.New(inbound.Deps{Store: a, Numbers: a, Tasks: a.tasks, Specs: a, Allowed: a, Crons: a, Clock: a.clock, Config: cfg})
}

func TestAPullRequestEventOnARepositoryThatCannotRunStartsNothingAndTheDeliverySaysWhy(t *testing.T) {
	refuse := &refusingShop{}
	a, svc := newAdmitWorld(t, refuse)
	occ := domain.Occurrence{
		Incoming: domain.Incoming{Source: "github", Name: domain.EventPullRequest, Action: "opened", Repo: shop, Payload: []byte("{}")},
		Event:    domain.Event{Source: "github", Group: "pr-90", Rev: "head1"}, Ref: "refs/pull/90/head", Commit: "head1",
	}
	res, err := svc.Receive(context.Background(), domain.Inbound{Source: "github", DeliveryID: "d-1", Event: "pull_request", Action: "opened", Occurrence: &occ})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 0 || !strings.Contains(res.Outcome, "started 0 of 1 tasks, passed over: PR evidence: "+shopCannotRun) {
		t.Errorf("the delivery started %v with the outcome %q, want none and the reason", res.Tasks, res.Outcome)
	}
	if n := len(a.Tasks()); n != 0 {
		t.Errorf("the refused event made %d tasks", n)
	}
	if stored := a.events["d-1"].Outcome; stored != res.Outcome {
		t.Errorf("the stored outcome is %q, want %q", stored, res.Outcome)
	}
	if len(refuse.asked) != 1 || refuse.asked[0] != shop {
		t.Errorf("Admit was asked about %v, want shop-web once for the delivery", refuse.asked)
	}
}

func TestAPullRequestEventOnARepositoryThatCanRunStartsItsTaskAndAsksAdmitOnceOutsideTheTransaction(t *testing.T) {
	var asked []domain.Repo
	cfg := task.Config{TimeLimit: time.Hour, KeepWindow: 24 * time.Hour, Admit: func(_ context.Context, repo domain.Repo) error {
		asked = append(asked, repo)
		return nil
	}}
	a := &admitWorld{mentionWorld: newMentionWorld(t, cfg)}
	svc := inbound.New(inbound.Deps{Store: a, Numbers: a, Tasks: a.tasks, Specs: a, Allowed: a, Crons: a, Clock: a.clock, Config: cfg})
	occ := domain.Occurrence{
		Incoming: domain.Incoming{Source: "github", Name: domain.EventPullRequest, Action: "opened", Repo: shop, Payload: []byte("{}")},
		Event:    domain.Event{Source: "github", Group: "pr-90", Rev: "head1"}, Ref: "refs/pull/90/head", Commit: "head1",
	}
	res, err := svc.Receive(context.Background(), domain.Inbound{Source: "github", DeliveryID: "d-1", Event: "pull_request", Action: "opened", Occurrence: &occ})
	if err != nil || len(res.Tasks) != 1 || len(a.Tasks()) != 1 {
		t.Fatalf("the delivery started %v, %v, want its one task", res.Tasks, err)
	}
	if len(asked) != 1 || asked[0] != shop {
		t.Errorf("Admit was asked about %v, want shop-web once, before the transaction and not again for the task", asked)
	}
}

func TestAScheduleFiringOnARepositoryThatCannotRunStartsNothingAndItsDeliverySaysWhy(t *testing.T) {
	a, svc := newAdmitWorld(t, &refusingShop{})
	if err := svc.Tick(context.Background(), time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if n := len(a.Tasks()); n != 0 {
		t.Errorf("the refused firing made %d tasks", n)
	}
	if len(a.events) != 1 {
		t.Fatalf("%d deliveries stored, want the firing's", len(a.events))
	}
	for _, ev := range a.events {
		if !strings.Contains(ev.Outcome, "passed over: Nightly: "+shopCannotRun) {
			t.Errorf("the firing's outcome is %q, want it to say why", ev.Outcome)
		}
	}
}

// byLink reads a pull request link of either repository as the GitHub adapter does.
type byLink struct{ *world }

func (w byLink) Occurrence(_ context.Context, link string) (domain.Occurrence, error) {
	repo := shop
	if strings.Contains(link, "/shop-lib/") {
		repo = lib
	}
	return domain.Occurrence{
		Incoming: domain.Incoming{Source: "github", Repo: repo, Payload: []byte("{}")},
		Event:    domain.Event{Source: "github", Group: "pr-" + domain.EventGroup(link), Rev: "head1"}, Ref: "refs/pull/7/head", Commit: "head1",
	}, nil
}

func (w byLink) Allowed(context.Context) ([]domain.Repo, error) { return []domain.Repo{shop, lib}, nil }

func TestATryWithSeveralCasesWhoseLaterCaseCannotRunStartsNoTaskAndNamesTheCase(t *testing.T) {
	w := byLink{&world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}}}
	refuse := &refusingLib{}
	svc := inbound.New(inbound.Deps{Specs: w, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Config: task.Config{Admit: refuse.admit}})
	const shopCase, libCase = "https://github.com/example-org/shop-web/pull/90", "https://github.com/example-org/shop-lib/pull/7"
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{shopCase, libCase}, Change: domain.SpecVersions{Version: 1}, N: 1}
	id, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{})
	var refused *domain.StartRefusedError
	if !errors.As(err, &refused) || refused.Reason != libCannotRun || refused.Case != libCase {
		t.Fatalf("Try %d, %v; want a refusal of %s with %q", id, err, libCase, libCannotRun)
	}
	if id != 0 || len(w.started) != 0 {
		t.Errorf("Try %d started %d tasks, want none, not even the first case", id, len(w.started))
	}
}

const libCannotRun = "example-org/billing is a submodule of example-org/shop-lib, but the GitHub App is not installed on it. " +
	"Install the App on it, or remove the submodule. A permissions line cannot help."

type refusingLib struct{}

func (refusingLib) admit(_ context.Context, repo domain.Repo) error {
	if repo == lib {
		return &domain.StartRefusedError{Reason: libCannotRun}
	}
	return nil
}
