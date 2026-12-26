package inbound_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

func startBoth(t *testing.T, change domain.SpecVersions) homeTryWorld {
	t.Helper()
	w := newHomeTryWorld()
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{tryCase}, Change: change, N: 1}
	if _, err := w.service().StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	return w
}

func TestATryOfADraftAndAHomeRefRunsTheDraftAtTheRefAndTheLiveTextAtTheBaseRef(t *testing.T) {
	w := startBoth(t, domain.SpecVersions{Text: "a draft prompt", AtHome: domain.HomeRefs{Ref: "feature", BaseRef: "release"}})
	cand, base := w.started[0], w.started[1]
	if cand.Prompt != "a draft prompt" || cand.HomeCommit != "feature-home" || cand.Heads[teamHome] != "feature-home" {
		t.Errorf("the candidate ran %q at home %q and pins the home repository at %q, want the draft at feature-home", cand.Prompt, cand.HomeCommit, cand.Heads[teamHome])
	}
	if base.Prompt != "the live prompt" || base.SpecVersion != 2 || base.HomeCommit != "release-home" || base.Heads[teamHome] != "release-home" {
		t.Errorf("the baseline ran %q at v%d at home %q and pins the home repository at %q, want the live text at release-home", base.Prompt, base.SpecVersion, base.HomeCommit, base.Heads[teamHome])
	}
	if cand.Heads[lib] != "lib-tip" || base.Heads[lib] != "lib-tip" {
		t.Errorf("shop-lib is pinned at %q and %q, want its default branch's head for both arms", cand.Heads[lib], base.Heads[lib])
	}
}

func TestATryOfASavedVersionAndAHomeRefRunsTheBaselineAtTheNewestHomeWhenItNamesNoBaseRef(t *testing.T) {
	w := startBoth(t, domain.SpecVersions{Version: 1, AtHome: domain.HomeRefs{Ref: "feature"}})
	cand, base := w.started[0], w.started[1]
	if cand.Prompt != "the old prompt" || cand.SpecVersion != 1 || cand.HomeCommit != "feature-home" {
		t.Errorf("the candidate ran %q at v%d at home %q, want v1 at feature-home", cand.Prompt, cand.SpecVersion, cand.HomeCommit)
	}
	if base.Prompt != "the live prompt" || base.SpecVersion != 2 || base.HomeCommit != "home-newest" || base.Heads[teamHome] != "home-newest" {
		t.Errorf("the baseline ran %q at v%d at home %q, want the live v2 at the newest home", base.Prompt, base.SpecVersion, base.HomeCommit)
	}
}

func TestATryOfADraftAndAHomeRefStartsNothingWhenTheHomeChangeCannotChangeWhatTheArmsRun(t *testing.T) {
	w := newHomeTryWorld()
	tasksOnly := errors.New("the home change is to task files alone")
	svc := inbound.New(inbound.Deps{
		Specs: w, SpecsAt: w.specsAt, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Branches: w, HomeRepo: teamHome,
		TryHome: func(context.Context, domain.HomeRefs) error { return tasksOnly },
	})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{tryCase}, Change: domain.SpecVersions{Text: "a draft prompt", AtHome: domain.HomeRefs{Ref: "feature"}}, N: 1}
	if id, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); id != 0 || !errors.Is(err, tasksOnly) || len(w.started) != 0 {
		t.Errorf("Try %d, %v, started %d, want the home check's refusal and no task", id, err, len(w.started))
	}
}
