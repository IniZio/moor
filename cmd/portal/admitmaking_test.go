package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

const makingBoundForTests = 50 * time.Millisecond

func makingOf(reads *readSets) error {
	return admitMaking(reads, makingBoundForTests)(context.Background(), shopWeb)
}

const uiKitNotInstalled = "example-org/ui-kit is a submodule of example-org/shop-web, but the GitHub App is not installed on it. " +
	"Install the App on it, or remove the submodule. A permissions line cannot help."

func TestASubmoduleTheAppIsNotInstalledOnRefusesTheTaskWhenItIsMadeWithTheSentenceOfItsStart(t *testing.T) {
	t.Parallel()
	reads := submoduleRead([]string{"../ui-kit.git"}, shopWeb)
	var refused *domain.StartRefusedError
	if err := makingOf(reads); !errors.As(err, &refused) || refused.Reason != uiKitNotInstalled || refused.Case != "" {
		t.Fatalf("making got %v, want it refused with %q", err, uiKitNotInstalled)
	}
	var atStart *machine.RefusedStart
	if err := startOf(reads); !errors.As(err, &atStart) || atStart.Reason != uiKitNotInstalled {
		t.Fatalf("the start got %v, want the same sentence", err)
	}
}

func TestARepoSpecReadTheAppIsNotInstalledOnRefusesTheTaskWhenItIsMade(t *testing.T) {
	t.Parallel()
	missing := domain.Repo{Host: "github.com", Path: "example-org/missing"}
	reads := submoduleRead(nil, shopWeb)
	reads.specReads = func(context.Context, domain.SettingsRepo) ([]domain.Repo, error) { return []domain.Repo{missing}, nil }
	var refused *domain.StartRefusedError
	err := makingOf(reads)
	var atStart *machine.RefusedStart
	if !errors.As(err, &refused) || !errors.As(startOf(reads), &atStart) || refused.Reason != atStart.Reason {
		t.Fatalf("making got %v, the start got %v, want one sentence", err, startOf(reads))
	}
}

func TestASubmoduleTheAppIsInstalledOnOrNoSubmoduleMakesTheTask(t *testing.T) {
	t.Parallel()
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	if err := makingOf(submoduleRead([]string{"../ui-kit.git"}, shopWeb, ui)); err != nil {
		t.Errorf("a submodule the App covers refused the task: %v", err)
	}
	if err := makingOf(submoduleRead(nil, shopWeb)); err != nil {
		t.Errorf("no submodule refused the task: %v", err)
	}
}

func TestAForgeThatFailsWhenATaskIsMadeLeavesItToTheStartToDecide(t *testing.T) {
	t.Parallel()
	reads := newReadSets(stubForge{fail: errors.New("dial tcp: connection refused")}, nil, nil)
	if err := makingOf(reads); err != nil {
		t.Fatalf("a GitHub error at making refused the task: %v", err)
	}
	var atStart *machine.RefusedStart
	if err := startOf(reads); !errors.As(err, &atStart) {
		t.Fatalf("the start got %v, want it refused on the same error", err)
	}
}

// slowForge answers no ask until its caller gives up.
type slowForge struct{ stubForge }

func (slowForge) DefaultCommit(ctx context.Context, _ domain.Repo) (domain.Commit, error) {
	<-ctx.Done()
	return "", ctx.Err() //nolint:wrapcheck // a test double
}

func TestAForgeThatAnswersPastTheBoundWhenATaskIsMadeLeavesItToTheStartToDecide(t *testing.T) {
	t.Parallel()
	reads := newReadSets(slowForge{}, nil, nil)
	began := time.Now()
	err := admitMaking(reads, makingBoundForTests)(context.Background(), shopWeb)
	if err != nil {
		t.Fatalf("a GitHub that did not answer in time refused the task: %v", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("making waited %v on GitHub, want about %v", took, makingBoundForTests)
	}
}

func TestASubmoduleAddedAfterTheTaskIsMadeIsStillRefusedAtItsStart(t *testing.T) {
	t.Parallel()
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": "", "c2": gitModules("../ui-kit.git")}}
	reads := newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{shopWeb}, nil }, nil)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	reads.now = func() time.Time { return now }
	if err := makingOf(reads); err != nil {
		t.Fatalf("a repository with no submodule refused the task: %v", err)
	}
	forge.heads[shopWeb] = "c2"
	now = now.Add(headFresh)
	var atStart *machine.RefusedStart
	if err := startOf(reads); !errors.As(err, &atStart) || atStart.Reason != uiKitNotInstalled {
		t.Fatalf("the start got %v, want it refused for the submodule added since", err)
	}
}
