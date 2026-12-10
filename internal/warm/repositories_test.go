package warm_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/warm/warmtest"
)

type machines struct {
	clock        *tasktest.Clock
	off          map[domain.RunnerID]bool
	box, content string
	revoked      domain.RunnerID
}

func (m *machines) Machines(context.Context) ([]domain.Machine, error) {
	var out []domain.Machine
	for _, id := range []domain.RunnerID{"m1", "m2"} {
		mc := domain.Machine{ID: id, Name: "build-" + string(id[1:]), PubKey: []byte("k"), Holder: "replica", HeardAt: m.clock.Now(), BoxImage: m.box, BoxContent: m.content, Layout: domain.MachineLayoutPerRepo}
		if id == m.revoked {
			mc.RevokedAt = m.clock.Now()
		}
		if m.off[id] {
			mc.Holder = ""
		}
		out = append(out, mc)
	}
	return out, nil
}

type folders struct {
	*home
	list []domain.Repo
}

func (f folders) Folders() ([]domain.Repo, error) { return f.list, nil }

func repoRig(t *testing.T, allow ...domain.Repo) (*rig, *machines) {
	t.Helper()
	r := newRig(t)
	r.svc.Wait()
	ms := &machines{clock: r.clock, off: map[domain.RunnerID]bool{}, box: "box@sha256:1", content: boxContent}
	r.box = boxContent
	r.mem = warmtest.NewMemory()
	r.svc = warm.New(warm.Config{
		Store: r.mem, Forge: r.forge, Home: folders{r.home, []domain.Repo{{Host: "github.com", Path: "example-org/docs"}}},
		Allowed: allowed(allow), Machines: ms, Clock: r.clock, BoxImage: "box@sha256:1",
	})
	return r, ms
}

func (r *rig) buildNow(repo domain.Repo) (domain.BuildQueued, error) {
	r.t.Helper()
	defer r.svc.Wait()
	q, err := r.svc.BuildNow(context.Background(), repo, "Mia")
	if err != nil {
		return q, fmt.Errorf("build now: %w", err)
	}
	return q, nil
}

func readyShop(t *testing.T) *rig {
	t.Helper()
	r, _ := repoRig(t, shop)
	r.mem.Ran(shop, "m1", r.clock.Now())
	if err := r.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.built("m1", "")
	r.clock.Advance(time.Hour)
	return r
}

func (r *rig) phases(repo domain.Repo, m domain.RunnerID) []string {
	var out []string
	for _, w := range r.rows(repo, m) {
		out = append(out, string(w.Phase)+":"+domain.BaseKey(w.Key)[:6]+map[bool]string{true: "+", false: ""}[w.Key != domain.BaseKey(w.Key)])
	}
	return out
}

func TestBuildNowQueuesTheCurrentKeyOnEveryLinkedMachineThoughAReadyStateHasIt(t *testing.T) {
	r, ms := repoRig(t, shop)
	ms.off["m2"] = true
	r.mem.Ran(shop, "m1", r.clock.Now())
	if err := r.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.built("m1", "")
	key := r.key(shop)[:6]
	if got := r.phases(shop, "m1"); !slices.Equal(got, []string{"ready:" + key}) {
		t.Fatalf("before the rebuild %v", got)
	}
	r.clock.Advance(time.Minute)
	q, err := r.buildNow(shop)
	if err != nil || !slices.Equal(q.Queued, []string{"build-1"}) || len(q.Busy) != 0 {
		t.Fatalf("build now = %+v, %v, want one build on the linked machine only", q, err)
	}
	if got := r.phases(shop, "m1"); !slices.Equal(got, []string{"queued:" + key + "+", "ready:" + key}) {
		t.Errorf("rows %v, want the rebuild queued beside the ready state", got)
	}
	if got := r.rows(shop, "m2"); len(got) != 0 {
		t.Errorf("an offline machine got %v", got)
	}
	if again, err := r.buildNow(shop); err != nil || len(again.Queued) != 0 || !slices.Equal(again.Busy, []string{"build-1"}) {
		t.Errorf("a second build now = %+v, %v, want the first one kept", again, err)
	}
	if err := r.svc.Sweep(context.Background()); err != nil || len(r.rows(shop, "m1")) != 2 {
		t.Errorf("a sweep after a rebuild queued %v, %v, want none", r.phases(shop, "m1"), err)
	}
}

func TestAFailedRebuildKeepsTheReadyStateAndAReadyOneReplacesIt(t *testing.T) {
	r := readyShop(t)
	if _, err := r.buildNow(shop); err != nil {
		t.Fatal(err)
	}
	r.built("m1", "make: *** [setup] Error 2")
	pick := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	if pick.Use == nil || pick.Use.Key != r.key(shop) || pick.Failed == nil || domain.BaseKey(pick.Failed.Key) != r.key(shop) {
		t.Fatalf("pick after a failed rebuild = %+v, want the ready state used and the failure named", pick)
	}
	r.clock.Advance(time.Hour)
	if _, err := r.buildNow(shop); err != nil {
		t.Fatal(err)
	}
	b := r.built("m1", "")
	if pick = r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true); pick.Use == nil || pick.Use.Key != b.Row.Key || pick.Failed != nil {
		t.Fatalf("pick after a ready rebuild = %+v, want the rebuild used", pick)
	}
	r.wantOlderTidied(shop)
}

// wantOlderTidied checks Tidy removes the plain key's state, which the rebuild is newer than, and that no sweep then queues it again.
func (r *rig) wantOlderTidied(repo domain.Repo) {
	r.t.Helper()
	var removed []string
	remove := func(_ context.Context, keys []string) ([]string, error) { removed = keys; return nil, nil }
	if err := r.svc.Tidy(context.Background(), "m1", false, remove); err != nil {
		r.t.Fatal(err)
	}
	if !slices.Equal(removed, []string{r.key(repo)}) {
		r.t.Errorf("tidy removed %v, want the older state of the same inputs", removed)
	}
	if err := r.svc.Sweep(context.Background()); err != nil || len(r.rows(repo, "m1")) != 2 {
		r.t.Errorf("a sweep queued a build again: %v, %v", r.phases(repo, "m1"), err)
	}
}

func TestAFailedKeyIsQueuedByNoTriggerUntilAnInputChangesAndBuildNowStillForcesIt(t *testing.T) {
	r, _ := repoRig(t, shop)
	ctx := context.Background()
	r.mem.Ran(shop, "m1", r.clock.Now())
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	failed := r.built("m1", "check out: fatal: transport 'ssh' not allowed")
	r.clock.Advance(time.Hour)
	same := r.home.at[""]
	same.Commit = "h2"
	r.home.at[""], r.home.at["h2"] = same, same
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	r.svc.Pushed(shop, "main")
	r.svc.Joined([]domain.Repo{shop})
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if got := r.phases(shop, "m1"); !slices.Equal(got, []string{"failed:" + failed.Row.Key[:6]}) {
		t.Fatalf("after a home push that left the setup line and patches, a push, a join and a task: %v, want only the failure", got)
	}
	if q, err := r.buildNow(shop); err != nil || !slices.Contains(q.Queued, "build-1") {
		t.Fatalf("build now after a failure: %+v, %v", q, err)
	}
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b2"}}}
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if rows := r.rows(shop, "m1"); rows[0].Phase != domain.WarmQueued || domain.BaseKey(rows[0].Key) == failed.Row.Key {
		t.Errorf("a changed dependency file did not queue its new key: %+v", rows[0])
	}
}

func (r *rig) namingBox(ms *machines, image string) {
	r.svc.Wait()
	r.svc = warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop}, Machines: ms, Clock: r.clock, BoxImage: image})
}

func TestANewTagOfTheSameBoxImageContentQueuesNoBuildAndNewContentDoes(t *testing.T) {
	r := readyShop(t)
	ctx := context.Background()
	ms := &machines{clock: r.clock, off: map[domain.RunnerID]bool{}, box: "box:2", content: boxContent}
	r.namingBox(ms, "box:2")
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.phases(shop, "m1"); len(got) != 1 || got[0] != "ready:"+r.key(shop)[:6] {
		t.Fatalf("a new tag of the same content: %v, want the ready state alone", got)
	}
	ms.content = "sha256:new"
	r.box = ms.content
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.phases(shop, "m1"); len(got) != 2 || got[0] != "queued:"+r.key(shop)[:6] {
		t.Fatalf("new Box image content: %v, want its key queued", got)
	}
}

func TestATaskStartsColdOnceTheMachinesBoxImageChangesUntilTheRebuildIsReady(t *testing.T) {
	r := readyShop(t)
	ctx := context.Background()
	built := r.key(shop)
	r.namingBox(&machines{clock: r.clock, off: map[domain.RunnerID]bool{}, box: "box@sha256:1", content: "sha256:new"}, "box@sha256:1")
	r.box = "sha256:new"
	if p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true); p.Use != nil || p.Cold != domain.ColdOldBox {
		t.Fatalf("pick after the Box image changed = %+v", p)
	}
	if got := r.phases(shop, "m1"); len(got) != 2 || got[0] != "queued:"+r.key(shop)[:6] || got[1] != "ready:"+built[:6] {
		t.Fatalf("rows %v, want the new key queued beside the old ready state", got)
	}
	r.built("m1", "")
	if p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true); p.Use == nil || p.Use.Key != r.key(shop) {
		t.Fatalf("pick once the rebuild is ready = %+v", p)
	}
}

func TestAStateStaleOnlyByItsDependencyFilesIsStillUsedWhileItsRebuildWaits(t *testing.T) {
	r := readyShop(t)
	ctx := context.Background()
	built := r.key(shop)
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b2"}}}
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true); p.Use == nil || p.Use.Key != built {
		t.Fatalf("pick = %+v, want the ready state %s", p, built[:6])
	}
}

func TestAMachineIsNotQueuedUntilItsRunnerGivesTheContentOfTheImageNamed(t *testing.T) {
	r, ms := repoRig(t, shop)
	ctx := context.Background()
	r.mem.Ran(shop, "m1", r.clock.Now())
	r.namingBox(ms, "box:2")
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if got := r.phases(shop, "m1"); len(got) != 0 {
		t.Fatalf("a machine whose runner gave the content of the image named before: %v, want nothing queued", got)
	}
	if q, err := r.buildNow(shop); err != nil || len(q.Queued) != 0 || !slices.Equal(q.Waiting, []string{"build-1", "build-2"}) {
		t.Fatalf("build now: %+v, %v, want each machine waiting for its runner", q, err)
	}
	ms.box = "box:2"
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.phases(shop, "m1"); len(got) != 1 || got[0] != "queued:"+r.key(shop)[:6] {
		t.Fatalf("once the runner gave it: %v, want the key queued", got)
	}
}

func TestBuildNowRefusesWhatCannotBuild(t *testing.T) {
	r, ms := repoRig(t, shop, api)
	other := domain.Repo{Host: "github.com", Path: "example-org/other"}
	if _, err := r.buildNow(other); !errors.Is(err, domain.ErrNotAllowed) {
		t.Errorf("a repository outside the list: %v", err)
	}
	r.home.at[""] = warm.HomeRepo{Commit: "h2"}
	if _, err := r.buildNow(shop); !errors.Is(err, domain.ErrNoSetupLine) {
		t.Errorf("a repository with no setup line: %v", err)
	}
	r.home.at[""] = warm.HomeRepo{Commit: "h1", Setup: "make setup"}
	ms.off["m1"], ms.off["m2"] = true, true
	if _, err := r.buildNow(shop); !errors.Is(err, domain.ErrNoMachineAlive) {
		t.Errorf("no machine online: %v", err)
	}
	if len(r.rows(shop, "m1")) != 0 {
		t.Error("a refused build queued a row")
	}
}

func TestRepositoriesListTheAllowedAndTheOnesWithAHomeFolderWithEachMachinesRows(t *testing.T) {
	r, _ := repoRig(t, shop)
	r.home.at[""] = warm.HomeRepo{Commit: "h1", Setup: "make setup", Skills: 2}
	r.mem.Ran(shop, "m1", r.clock.Now())
	if err := r.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.built("m1", "")
	got, err := r.svc.Repositories(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("repositories %+v, %v", got, err)
	}
	docs, web := got[0], got[1]
	if docs.Repo.Path != "example-org/docs" || docs.Allowed || len(docs.Machines) != 2 {
		t.Errorf("the home-only repository = %+v", docs)
	}
	if web.Repo != shop || !web.Allowed || web.Setup != "make setup" || web.HomeCommit != "h1" || web.Skills != 2 {
		t.Fatalf("the allowed repository = %+v", web)
	}
	wantMachines(t, web.Machines)
	if _, err := r.svc.Repository(context.Background(), domain.Repo{Host: "github.com", Path: "Example-Org/Shop-Web"}); err != nil {
		t.Errorf("the name compares without case: %v", err)
	}
	if _, err := r.svc.Repository(context.Background(), api); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a repository on neither list: %v", err)
	}
}

func wantMachines(t *testing.T, ms []domain.RepositoryMachine) {
	t.Helper()
	if len(ms) != 2 {
		t.Fatalf("machines %+v, want both", ms)
	}
	if m1 := ms[0]; m1.Name != "build-1" || m1.Pick().Use == nil || m1.Active() != nil || m1.Last() == nil {
		t.Errorf("m1 = %+v", m1)
	}
	if m2 := ms[1]; len(m2.Rows) != 0 || m2.Last() != nil {
		t.Errorf("m2 = %+v", m2)
	}
}

func TestABuildKeepsItsOutputAndSizeWhenReadyAndItsOutputWhenFailed(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.mem.Ran(shop, "m1", r.clock.Now())
	r.mem.Ran(api, "m1", r.clock.Now())
	if err := r.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	ready, _, _ := r.svc.Next(ctx, "m1")
	done := domain.WarmState{Key: ready.Row.Key, Image: "img", Volume: "vol", BuiltAt: r.clock.Now(), Output: "step 1\nstep 2", ImageBytes: 5 << 30}
	if err := r.svc.Done(ctx, ready, done, ""); err != nil {
		t.Fatal(err)
	}
	failed, _, _ := r.svc.Next(ctx, "m1")
	if err := r.svc.Done(ctx, failed, domain.WarmState{Output: "oops\nmake: Error 2"}, "make: Error 2"); err != nil {
		t.Fatal(err)
	}
	var got []domain.WarmRow
	for _, repo := range []domain.Repo{shop, api} {
		got = append(got, r.rows(repo, "m1")...)
	}
	byPhase := map[domain.WarmPhase]domain.WarmRow{got[0].Phase: got[0], got[1].Phase: got[1]}
	if w := byPhase[domain.WarmReady]; w.Output != "step 1\nstep 2" || w.ImageBytes != 5<<30 || w.EndedAt.IsZero() {
		t.Errorf("ready row = %+v", w)
	}
	if w := byPhase[domain.WarmFailed]; w.Output != "oops\nmake: Error 2" || w.Failure != "make: Error 2" || w.EndedAt.IsZero() {
		t.Errorf("failed row = %+v", w)
	}
}

type mirrorList []domain.MirrorRow

func (m mirrorList) AllGitMirrors(context.Context) ([]domain.MirrorRow, error) { return m, nil }

func TestEachMachineOfARepositoryCarriesItsGitMirror(t *testing.T) {
	r, ms := repoRig(t, shop)
	onM2 := domain.MirrorRow{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Machine: "m2", SizeBytes: 84_000_000}
	other := domain.MirrorRow{Repo: domain.Repo{Host: "github.com", Path: "example-org/docs"}, Machine: "m1", SizeBytes: 5}
	r.svc = warm.New(warm.Config{
		Store: r.mem, Forge: r.forge, Home: folders{r.home, nil}, Allowed: allowed{shop}, Machines: ms, Clock: r.clock,
		BoxImage: "box@sha256:1", Mirrors: mirrorList{other, onM2},
	})
	info, err := r.svc.Repository(context.Background(), shop)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Machines) != 2 || info.Machines[0].Mirror != nil || info.Machines[1].Mirror == nil || *info.Machines[1].Mirror != onM2 {
		t.Errorf("the machines carry %+v, want m2 alone with the shop mirror", info.Machines)
	}
}
