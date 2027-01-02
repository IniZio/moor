package warm_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/warm/warmtest"
)

var (
	shop = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	api  = domain.Repo{Host: "github.com", Path: "example-org/api"}
)

type forge struct {
	heads map[domain.Repo]domain.WarmHead
}

func (f *forge) DefaultHead(_ context.Context, repo domain.Repo) (domain.WarmHead, error) {
	return f.heads[repo], nil
}

// home holds what the home gives at each commit, with the copy held under none. The unreachable one cannot be fetched.
type home struct {
	at          map[domain.Commit]warm.HomeRepo
	unreachable domain.Commit
}

func (h *home) Repository(commit domain.Commit, _ domain.Repo) (warm.HomeRepo, error) {
	if commit != "" && commit == h.unreachable {
		return warm.HomeRepo{}, errGitHub
	}
	if r, ok := h.at[commit]; ok {
		return r, nil
	}
	return h.at[""], nil
}

func (h *home) Folders() ([]domain.Repo, error) { return nil, nil }

type allowed []domain.Repo

func (a allowed) Allowed(context.Context) ([]domain.Repo, error) { return a, nil }

type rig struct {
	t     *testing.T
	mem   *warmtest.Memory
	clock *tasktest.Clock
	forge *forge
	home  *home
	svc   *warm.Service
	box   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		t: t, mem: warmtest.NewMemory(), clock: tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)),
		forge: &forge{heads: map[domain.Repo]domain.WarmHead{
			shop: {Branch: "main", Commit: "c1", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b1"}}},
			api:  {Branch: "trunk", Commit: "a1"},
		}},
		home: &home{at: map[domain.Commit]warm.HomeRepo{"": {Commit: "h1", Setup: "make setup", Patches: []domain.Patch{{Name: "a.patch", Diff: "d"}}}}},
	}
	r.home.at["h1"] = r.home.at[""]
	r.box = "box@sha256:1"
	r.svc = warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop, api}, Clock: r.clock, BoxImage: "box@sha256:1"})
	r.svc.Start(t.Context())
	t.Cleanup(r.svc.Wait)
	return r
}

func (r *rig) key(repo domain.Repo) string {
	h, hr := r.forge.heads[repo], r.home.at[""]
	return domain.WarmInputs{Repo: repo, Dir: domain.LayoutPerRepo.Dir(repo), Files: h.Files, Patches: hr.Patches, Setup: hr.Setup, Box: r.box}.Key()
}

func (r *rig) rows(repo domain.Repo, m domain.RunnerID) []domain.WarmRow {
	r.t.Helper()
	r.svc.Wait()
	rows, err := r.mem.WarmStates(context.Background(), repo, m)
	if err != nil {
		r.t.Fatal(err)
	}
	return rows
}

// built runs the machine's next build to its end, ready when failure is empty.
func (r *rig) built(m domain.RunnerID, failure string) domain.WarmBuild {
	r.t.Helper()
	ctx := context.Background()
	b, ok, err := r.svc.Next(ctx, m)
	if err != nil || !ok {
		r.t.Fatalf("next build on %s: %v, %v", m, ok, err)
	}
	got := domain.WarmState{Key: b.Row.Key, Image: "moor-warm:x", Volume: "moor-warm-x", BuiltAt: r.clock.Now(), Commit: "built-" + string(b.Row.Commit)}
	if err := r.svc.Done(ctx, b, got, failure); err != nil {
		r.t.Fatal(err)
	}
	return b
}

func TestTheFirstTaskOfARepositoryOnAMachineStartsColdAndQueuesItsBuild(t *testing.T) {
	r := newRig(t)
	p := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	if p.Use != nil || p.Cold != domain.ColdNone {
		t.Fatalf("pick = %+v", p)
	}
	rows := r.rows(shop, "m1")
	if len(rows) != 1 || rows[0].Key != r.key(shop) || rows[0].Phase != domain.WarmQueued || rows[0].Commit != "c1" || rows[0].HomeCommit != "h1" || rows[0].Branch != "main" {
		t.Fatalf("rows = %+v", rows)
	}
	if again := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true); again.Cold != domain.ColdBuilding {
		t.Errorf("a second task while it builds: %+v", again)
	}
	if len(r.rows(shop, "m1")) != 1 {
		t.Error("a second task queued a second build")
	}
}

func TestARunnerTooOldForWarmStatesQueuesNothing(t *testing.T) {
	r := newRig(t)
	if p := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", false); p.Cold != domain.ColdOld {
		t.Errorf("pick = %+v", p)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Errorf("rows = %+v", rows)
	}
}

func TestABuildGivesTheHomesSetupAndPatchesAndATaskThenStartsFromIt(t *testing.T) {
	r := newRig(t)
	r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	b := r.built("m1", "")
	if b.Setup != "make setup" || len(b.Patches) != 1 || b.Row.Phase != domain.WarmBuilding {
		t.Errorf("build = %+v", b)
	}
	p := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	if p.Use == nil || p.Use.Image != "moor-warm:x" || p.Use.Commit != "built-c1" || p.Use.Branch != "main" {
		t.Fatalf("pick = %+v", p)
	}
	if line := p.Line(r.clock.Now()); !strings.HasPrefix(line, "Warm state "+r.key(shop)[:6]+" from main at built-c") {
		t.Errorf("line %q", line)
	}
}

func TestAFailedBuildKeepsTheLastReadyStateAndRecordsWhy(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	first := r.built("m1", "")
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b2"}}}
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	r.built("m1", "npm ERR! 404")
	p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if p.Use == nil || p.Use.Key != first.Row.Key || p.Failed == nil || p.Failed.Failure != "npm ERR! 404" {
		t.Fatalf("pick = %+v", p)
	}
	if line := p.Line(r.clock.Now()); !strings.Contains(line, "failed: npm ERR! 404") {
		t.Errorf("line %q", line)
	}
}

func TestAPushToTheDefaultBranchQueuesTheNewKeyOnlyWhereTheRepositoryRanLately(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		r.svc.Pick(ctx, shop, domain.LayoutPerRepo, m, true)
	}
	r.svc.Wait()
	r.built("m1", "")
	r.clock.Advance(domain.WarmKeepUnused + time.Hour)
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m3", true)
	r.svc.Wait()
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b2"}}}
	r.svc.Pushed(shop, "feature")
	if rows := r.rows(shop, "m3"); len(rows) != 1 {
		t.Fatalf("a push to another branch queued a build: %+v", rows)
	}
	r.svc.Pushed(shop, "main")
	newKey := r.key(shop)
	if rows := r.rows(shop, "m3"); len(rows) != 1 || rows[0].Key != newKey || rows[0].Commit != "c2" {
		t.Errorf("m3, where shop ran lately, has %+v", rows)
	}
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		if slices.ContainsFunc(r.rows(shop, m), func(w domain.WarmRow) bool { return w.Key == newKey }) {
			t.Errorf("%s, idle past %s, got the new key", m, domain.WarmKeepUnused)
		}
	}
}

func TestASweepQueuesAChangedKeyInPlaceOfAQueuedOneAndLeavesAnUnchangedOne(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Pick(ctx, api, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.home.at[""] = warm.HomeRepo{Commit: "h2", Setup: "make setup-ci"}
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []domain.Repo{shop, api} {
		rows := r.rows(repo, "m1")
		if len(rows) != 1 || rows[0].Key != r.key(repo) || rows[0].HomeCommit != "h2" {
			t.Errorf("%s after a home change: %+v", repo, rows)
		}
	}
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 1 {
		t.Errorf("a sweep with no change queued again: %+v", rows)
	}
}

func TestARepositoryWithNoSetupLineQueuesNoBuildAndItsTasksSayWhy(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.home.at[""] = warm.HomeRepo{Commit: "h0"}
	p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if p.Use != nil || p.Line(r.clock.Now()) != "Cold: this repository's settings have no setup command" {
		t.Fatalf("pick %+v, line %q", p, p.Line(r.clock.Now()))
	}
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Fatalf("a repository with no setup queued %+v", rows)
	}
	r.home.at[""] = warm.HomeRepo{Commit: "h1", Setup: "make setup"}
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Phase != domain.WarmQueued || rows[0].HomeCommit != "h1" {
		t.Errorf("after the home added a setup line: %+v", rows)
	}
}

func TestASweepDropsTheQueuedBuildOfARepositoryWhoseSetupLineWasRemoved(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.home.at[""] = warm.HomeRepo{Commit: "h2"}
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b2"}}}
	r.svc.Pushed(shop, "main")
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Errorf("rows after the setup line went: %+v", rows)
	}
}
