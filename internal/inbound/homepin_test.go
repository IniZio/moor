package inbound_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// teamHome is the repository the portal's home is fetched from.
var teamHome = domain.Repo{Host: domain.DefaultRepoHost, Path: "example-org/team-home"}

// homeTryWorld is a portal whose home is a repository: its saved task grants a read of shop-lib and of the home itself,
// the home holds the saved task at each ref at a commit of its own, and the default branch of each repository has a head.
type homeTryWorld struct{ *world }

func newHomeTryWorld() homeTryWorld {
	forge := []domain.ForgeGrant{readOf(lib), readOf(teamHome)}
	tips := map[domain.Repo]domain.Commit{lib: "lib-tip", teamHome: "main-head"}
	return homeTryWorld{&world{head: 1, live: 2, texts: map[int]string{1: "the old prompt", 2: "the live prompt"}, forge: forge, tips: tips}}
}

func (w homeTryWorld) Allowed(context.Context) ([]domain.Repo, error) {
	return []domain.Repo{shop, lib, teamHome}, nil
}

// specsAt is the saved task at the ref, with the commit of the home it was read at.
func (w homeTryWorld) specsAt(ctx context.Context, ref string) ([]domain.SpecFile, error) {
	files, err := w.TaskSpecs(ctx)
	files[0].Commit = map[string]domain.Commit{"feature": "feature-home", "release": "release-home"}[ref]
	return files, err
}

func (w homeTryWorld) service() *inbound.Service {
	return inbound.New(inbound.Deps{
		Specs: w, SpecsAt: w.specsAt, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Branches: w, HomeRepo: teamHome,
		NewestHome: func(context.Context) (domain.Commit, error) { return "home-newest", nil },
	})
}

// startedBy tells which of the Try's tasks ran at the home commit.
func startedBy(t *testing.T, w *world, home domain.Commit) task.EventInput {
	t.Helper()
	for _, in := range w.started {
		if in.HomeCommit == home {
			return in
		}
	}
	t.Fatalf("no task started at home commit %q among %d", home, len(w.started))
	return task.EventInput{}
}

const tryCase = "https://github.com/example-org/shop-web/pull/90"

func TestAHomeTrysArmsPinTheHomeRepositoryAtTheirOwnHomeCommitAndEveryOtherRepositoryAtItsDefaultBranchHead(t *testing.T) {
	w := newHomeTryWorld()
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{tryCase}, Change: domain.HomeRefs{Ref: "feature", BaseRef: "release"}, N: 1}
	if _, err := w.service().StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	for _, home := range []domain.Commit{"feature-home", "release-home"} {
		got := startedBy(t, w.world, home)
		if got.Heads[teamHome] != home {
			t.Errorf("the arm at home %s pins the home repository at %q, want its home commit and not the default branch's head", home, got.Heads[teamHome])
		}
		if got.Heads[lib] != "lib-tip" {
			t.Errorf("the arm at home %s pins shop-lib at %q, want its default branch's head, lib-tip", home, got.Heads[lib])
		}
	}
}

func TestATryOfSavedTaskTextPinsTheHomeRepositoryOfBothArmsAtTheHomeCommitTheyRunAt(t *testing.T) {
	w := newHomeTryWorld()
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{tryCase}, Change: domain.SpecVersions{Text: "a draft prompt"}, N: 1}
	if _, err := w.service().StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	for i, got := range w.started {
		if got.HomeCommit != "home-newest" || got.Heads[teamHome] != "home-newest" || got.Heads[lib] != "lib-tip" {
			t.Errorf("task %d runs at home %q and pins the home repository at %q and shop-lib at %q, want the home commit it runs at and lib-tip",
				i, got.HomeCommit, got.Heads[teamHome], got.Heads[lib])
		}
	}
}

func TestAPlainRunPinsNoRepository(t *testing.T) {
	w := newHomeTryWorld()
	if _, err := w.service().Run(context.Background(), "PR evidence", tryCase, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 1 || len(w.started[0].Heads) != 0 || w.started[0].ArmRun != "" {
		t.Errorf("started %+v, want one task with no arm run and no pin", w.started)
	}
}

func TestATaskAnArmStartsPinsTheHomeRepositoryAtTheCallersHomeCommitWhateverTheCallersSavedTaskGrants(t *testing.T) {
	stale := armCaller()
	stale.Repos = append(stale.Repos, domain.TaskRepo{Repo: teamHome, Commit: "home-old"})
	for name, c := range map[string]struct {
		from domain.Task
		want domain.Commit
	}{"the caller's saved task does not grant the home repository": {armCaller(), "home-7"}, "the caller pins it at another commit": {stale, "home-7"}} {
		w := newStartWorld("Project map")
		w.home, w.grants = teamHome, []domain.ForgeGrant{readOf(teamHome), readOf(lib)}
		if _, err := w.start(c.from, "Project map", "x"); err != nil || len(w.started) != 1 {
			t.Fatalf("%s: err = %v, started %d", name, err, len(w.started))
		}
		got := w.started[0]
		if got.Heads[teamHome] != c.want || got.Heads[lib] != "lib-3" || got.Heads[other] != "other-5" {
			t.Errorf("%s: pins %v, want the home repository at %s and the others as the caller held them", name, got.Heads, c.want)
		}
	}
}

func TestATaskAnArmStartsOnTheHomeRepositoryItselfKeepsItsOwnCommitAndNoHomePin(t *testing.T) {
	w := newStartWorld("Project map")
	w.home = teamHome
	from := armCaller()
	from.Repo = teamHome
	if _, err := w.start(from, "Project map", "x"); err != nil || len(w.started) != 1 {
		t.Fatalf("err = %v, started %d", err, len(w.started))
	}
	if got := w.started[0]; got.Commit != "own-9" || got.Heads[teamHome] != "" {
		t.Errorf("commit %q, home pin %q, want its own repository's pin, own-9, and no home pin", got.Commit, got.Heads[teamHome])
	}
}

func TestATaskAPlainRunStartsPinsNoHomeRepository(t *testing.T) {
	w := newStartWorld("Project map")
	w.home, w.grants = teamHome, []domain.ForgeGrant{readOf(teamHome)}
	if _, err := w.start(caller(), "Project map", "x"); err != nil || len(w.started) != 1 {
		t.Fatalf("err = %v, started %d", err, len(w.started))
	}
	if got := w.started[0]; got.ArmRun != "" || len(got.Heads) != 0 {
		t.Errorf("arm run %q, pins %v, want a plain task with no pin", got.ArmRun, got.Heads)
	}
}

// readAtHome is a portal whose saved tasks are read from the home at a commit, as they are from a real one.
type readAtHome struct{ *startWorld }

func (w readAtHome) TaskSpecs(ctx context.Context) ([]domain.SpecFile, error) {
	files, err := w.startWorld.TaskSpecs(ctx)
	for i := range files {
		files[i].Commit = "home-read"
	}
	return files, err
}

func TestATaskAPlainRunStartsHoldsNoPinOfTheHomeRepositoryThoughItsSavedTaskWasReadAtAHomeCommit(t *testing.T) {
	w := newStartWorld("Project map")
	w.home, w.grants = teamHome, []domain.ForgeGrant{readOf(teamHome)}
	svc := inbound.New(inbound.Deps{Specs: readAtHome{w}, Allowed: w, Numbers: w, Tasks: w, Branches: w, Callers: w, RunText: w.RunText, HomeRepo: w.home})
	if _, err := svc.StartForTask(context.Background(), caller(), "Project map", "x", nil); err != nil || len(w.started) != 1 {
		t.Fatalf("err = %v, started %d", err, len(w.started))
	}
	got := w.started[0]
	if got.HomeCommit != "home-read" {
		t.Fatalf("the started task holds home commit %q, want home-read: the world must read the saved task at a home commit", got.HomeCommit)
	}
	if got.ArmRun != "" || got.Heads[teamHome] != "" {
		t.Errorf("arm run %q, home pin %q, want a plain task, which no Try measures, with no pin of the home repository", got.ArmRun, got.Heads[teamHome])
	}
}

func TestATaskATryMeasuresThatHasNoHomeCommitKeepsTheHeadOfTheHomeRepositorysDefaultBranch(t *testing.T) {
	w := newHomeTryWorld()
	svc := inbound.New(inbound.Deps{
		Specs: w, SpecsAt: w.specsAt, Saved: w, Allowed: w, Link: w, Numbers: w, Tasks: w, Tries: w, Branches: w, HomeRepo: teamHome,
		NewestHome: func(context.Context) (domain.Commit, error) { return "home-newest", nil },
	})
	in := domain.TryStart{Spec: "PR evidence", Cases: []string{tryCase}, Change: domain.HomeRefs{Ref: "bare", BaseRef: "bare-base"}, N: 1}
	if _, err := svc.StartTry(context.Background(), in, "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(w.started) != 2 {
		t.Fatalf("started %d tasks, want one per arm", len(w.started))
	}
	for i, got := range w.started {
		if got.HomeCommit != "" || !strings.HasPrefix(string(got.Heads[teamHome]), "main-head") || got.Heads[lib] != "lib-tip" {
			t.Errorf("task %d runs at home %q and pins the home repository at %q and shop-lib at %q, want no home commit, a head of the default branch (main-head, which the world moves on after each read) and lib-tip",
				i, got.HomeCommit, got.Heads[teamHome], got.Heads[lib])
		}
	}
}
