package warm_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

// removal is a machine's runner: it records the keys it was asked to remove, and keeps busy the keys it is told to.
type removal struct {
	mu    sync.Mutex
	asked [][]string
	busy  []string
	fail  error
}

func (m *removal) remove(_ context.Context, keys []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, slices.Clone(keys))
	return slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return !slices.Contains(m.busy, k) }), m.fail
}

func (m *removal) askedKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, a := range m.asked {
		out = append(out, a...)
	}
	return out
}

type settings struct {
	mu   sync.Mutex
	list []domain.Repo
	err  error
}

func (s *settings) Allowed(context.Context) ([]domain.Repo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list), s.err
}

func (s *settings) set(repos ...domain.Repo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = repos
}

const boxContent = "sha256:c0ffee"

type linkedMachines []domain.Machine

func (l linkedMachines) Machines(context.Context) ([]domain.Machine, error) { return l, nil }

// tidyRig is the rig with a settings list the test changes and the machines the portal knows.
func tidyRig(t *testing.T, machines ...domain.Machine) (*rig, *settings) {
	t.Helper()
	r := newRig(t)
	r.svc.Wait()
	if len(machines) == 0 {
		machines = []domain.Machine{{ID: "m1"}, {ID: "m2"}, {ID: "m3"}}
	}
	r.box = boxContent
	for i := range machines {
		machines[i].BoxImage, machines[i].BoxContent, machines[i].Layout = "box@sha256:1", boxContent, domain.MachineLayoutPerRepo
	}
	al := &settings{list: []domain.Repo{shop, api}}
	r.svc = warm.New(warm.Config{
		Store: r.mem, Forge: r.forge, Home: r.home, Allowed: al, Machines: linkedMachines(machines), Clock: r.clock, BoxImage: "box@sha256:1",
	})
	r.svc.Start(t.Context())
	t.Cleanup(r.svc.Wait)
	return r, al
}

func (r *rig) tidy(m domain.RunnerID, sweep bool, rm *removal) {
	r.t.Helper()
	r.svc.Wait()
	if err := r.svc.Tidy(context.Background(), m, sweep, rm.remove); err != nil {
		r.t.Fatalf("tidy %s: %v", m, err)
	}
}

func phases(rows []domain.WarmRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Key[:6]+":"+string(r.Phase))
	}
	return out
}

func (r *rig) newKey() string {
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c2", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b" + r.clock.Now().String()}}}
	return r.key(shop)
}

func TestAnOlderStateGoesOnceANewerOneIsReadyAndNoBoxRunsFromIt(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	oldKey := r.built("m1", "").Row.Key
	r.clock.Advance(time.Hour)
	newKey := r.newKey()
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	rm := &removal{}
	r.tidy("m1", false, rm)
	if len(rm.askedKeys()) != 0 {
		t.Fatalf("while the newer state is only queued, the machine was asked to remove %v", rm.askedKeys())
	}
	r.built("m1", "npm ERR! 404")
	r.tidy("m1", false, rm)
	if len(rm.askedKeys()) != 0 || len(r.rows(shop, "m1")) != 2 {
		t.Fatalf("a failed newer build removed %v, rows %v", rm.askedKeys(), phases(r.rows(shop, "m1")))
	}
	r.clock.Advance(time.Hour)
	r.forge.heads[shop] = domain.WarmHead{Branch: "main", Commit: "c3", Files: []domain.DepFile{{Path: "package-lock.json", Blob: "b3"}}}
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	thirdKey := r.built("m1", "").Row.Key

	rm.busy = []string{oldKey}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); !slices.Equal(got, []string{oldKey}) {
		t.Fatalf("the machine was asked to remove %v, want only the older ready state %s (not %s, the failed one)", got, oldKey[:6], newKey[:6])
	}
	if rows := r.rows(shop, "m1"); !slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == oldKey }) {
		t.Fatalf("a Box still runs from the older state, but its row went: %v", phases(rows))
	}
	rm.busy = nil
	r.tidy("m1", false, rm)
	rows := r.rows(shop, "m1")
	if slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == oldKey }) || !slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == thirdKey && w.Phase == domain.WarmReady }) {
		t.Errorf("once no Box runs from it the older row stays or the newest went: %v", phases(rows))
	}
}

func TestAMachinesStatesAreNotRemovedWhenTheRunnerFailsOrTheAllowedListCannotBeRead(t *testing.T) {
	r, al := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.built("m1", "")
	r.clock.Advance(time.Hour)
	r.newKey()
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	r.built("m1", "")
	rm := &removal{fail: errors.New("docker: no space")}
	if err := r.svc.Tidy(ctx, "m1", false, rm.remove); err == nil {
		t.Error("a failed removal gave no error")
	}
	if len(r.rows(shop, "m1")) != 2 {
		t.Errorf("rows after a failed removal: %v", phases(r.rows(shop, "m1")))
	}
	al.err = errors.New("settings do not parse")
	al.set()
	ok := &removal{}
	if err := r.svc.Tidy(ctx, "m1", false, ok.remove); err == nil || len(ok.askedKeys()) != 0 {
		t.Errorf("with the allowed list unreadable: %v, asked %v", err, ok.askedKeys())
	}
}

func TestAllOfARepositorysStatesGoADayAfterItsLastTaskOnTheMachineAndAnotherMachinesStay(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		r.svc.Pick(ctx, shop, domain.LayoutPerRepo, m, true)
	}
	r.svc.Wait()
	r.svc.Pick(ctx, api, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	k := map[domain.RunnerID]string{"m1": r.built("m1", "").Row.Key}
	r.built("m1", "")
	k["m2"] = r.built("m2", "").Row.Key
	r.clock.Advance(domain.WarmKeepUnused - time.Hour)
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m2", true)
	r.clock.Advance(2 * time.Hour)

	rm := &removal{}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); len(got) != 2 || !slices.Contains(got, k["m1"]) {
		t.Errorf("a day after the last task on m1 the machine was asked to remove %v, want both repositories' states", got)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Errorf("m1 still has rows %v", phases(rows))
	}
	m2 := &removal{}
	r.tidy("m2", false, m2)
	if len(m2.askedKeys()) != 0 || len(r.rows(shop, "m2")) != 1 {
		t.Errorf("m2 had a task 2 hours ago and lost %v", m2.askedKeys())
	}
}

func TestAStateStaysWhenATaskOfItsRepositoryRanThereWithinADay(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.built("m1", "")
	r.clock.Advance(domain.WarmKeepUnused + time.Hour)
	r.mem.Ran(shop, "m1", r.clock.Now().Add(-time.Hour))
	rm := &removal{}
	r.tidy("m1", false, rm)
	if len(rm.askedKeys()) != 0 || len(r.rows(shop, "m1")) != 1 {
		t.Errorf("a task an hour ago, yet the machine was asked to remove %v", rm.askedKeys())
	}
}

func TestAStatesGoAtOnceWhenItsRepositoryLeavesTheAllowedListWithItsQueuedAndFailedRowsToo(t *testing.T) {
	r, al := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.clock.Advance(time.Minute)
	r.svc.Pick(ctx, api, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	r.built("m1", "")
	r.built("m1", "setup failed")
	r.clock.Advance(time.Hour)
	r.newKey()
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	al.set(api)
	rm := &removal{}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); len(got) != 1 {
		t.Errorf("asked to remove %v, want shop's one ready state", got)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Errorf("shop's rows after it left the list: %v", phases(rows))
	}
	if rows := r.rows(api, "m1"); len(rows) != 1 {
		t.Errorf("api, still allowed, has %v", phases(rows))
	}
}

func TestABuildUnderWayIsLeftAloneWhenItsRepositoryLeavesTheListAndGoesOnceItIsReady(t *testing.T) {
	r, al := tidyRig(t)
	r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	b, _, _ := r.svc.Next(context.Background(), "m1")
	al.set(api)
	rm := &removal{}
	r.tidy("m1", false, rm)
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Phase != domain.WarmBuilding {
		t.Fatalf("a building row was touched: %v", phases(rows))
	}
	if err := r.svc.Done(context.Background(), b, domain.WarmState{Key: b.Row.Key, Image: "i", Volume: "v", BuiltAt: r.clock.Now()}, ""); err != nil {
		t.Fatal(err)
	}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); len(got) != 1 || len(r.rows(shop, "m1")) != 0 {
		t.Errorf("after the build ended: asked %v, rows %v", got, phases(r.rows(shop, "m1")))
	}
}

func TestASweepAsksTheMachineEvenWithNothingToRemoveSoItClearsWhatADeadBuildLeft(t *testing.T) {
	r, _ := tidyRig(t)
	rm := &removal{}
	r.tidy("m1", false, rm)
	if len(rm.asked) != 0 {
		t.Fatalf("with nothing to remove and no sweep the machine was asked %v", rm.asked)
	}
	r.tidy("m1", true, rm)
	if len(rm.asked) != 1 || len(rm.asked[0]) != 0 {
		t.Errorf("a sweep asked %v, want one request with no keys", rm.asked)
	}
}

func TestAHomePushThatAddsASetupLineQueuesTheBuildWhereATaskRanInTheLastThirtyDays(t *testing.T) {
	r, _ := tidyRig(t)
	r.home.at[""] = warm.HomeRepo{Commit: "h0"}
	r.home.at["h0"] = r.home.at[""]
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.mem.Ran(shop, "m1", r.clock.Now().Add(-10*24*time.Hour))
	r.mem.Ran(shop, "m2", r.clock.Now().Add(-20*24*time.Hour))
	r.mem.Ran(shop, "m3", r.clock.Now().Add(-40*24*time.Hour))
	r.mem.Ran(api, "m1", r.clock.Now().Add(-1*24*time.Hour))
	r.svc.Soon()
	r.svc.Wait()
	for _, m := range []domain.RunnerID{"m1", "m2", "m3"} {
		if rows := r.rows(shop, m); len(rows) != 0 {
			t.Fatalf("with no setup line shop queued %v on %s", phases(rows), m)
		}
	}
	r.home.at[""] = warm.HomeRepo{Commit: "h1", Setup: "make setup"}
	r.svc.Soon()
	r.svc.Wait()
	for m, want := range map[domain.RunnerID]int{"m1": 1, "m2": 1, "m3": 0} {
		if rows := r.rows(shop, m); len(rows) != want || (want == 1 && (rows[0].Key != r.key(shop) || rows[0].HomeCommit != "h1" || rows[0].Phase != domain.WarmQueued)) {
			t.Errorf("shop on %s after the home added a setup line: %v", m, phases(rows))
		}
	}
	if rows := r.rows(api, "m1"); len(rows) != 1 {
		t.Errorf("api on m1 (ran yesterday): %v", phases(rows))
	}
}

func linked(id domain.RunnerID, now time.Time) domain.Machine {
	return domain.Machine{ID: id, PubKey: []byte{1}, Holder: "replica-1", HeardAt: now}
}

func TestARepositoryJoiningTheAllowedListBuildsOnEveryLinkedMachineWhenItHasASetupLine(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	revoked := linked("m4", now)
	revoked.RevokedAt = now
	r, _ := tidyRig(t, linked("m1", now), linked("m2", now), domain.Machine{ID: "m3", PubKey: []byte{1}}, revoked)
	r.svc.Joined([]domain.Repo{shop})
	r.svc.Wait()
	for m, want := range map[domain.RunnerID]int{"m1": 1, "m2": 1, "m3": 0, "m4": 0} {
		if rows := r.rows(shop, m); len(rows) != want || (want == 1 && (rows[0].Key != r.key(shop) || rows[0].Phase != domain.WarmQueued)) {
			t.Errorf("shop on %s after it joined: %v", m, phases(rows))
		}
	}

	r.home.at[""] = warm.HomeRepo{Commit: "h0"}
	r.svc.Joined([]domain.Repo{api})
	r.svc.Wait()
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		if rows := r.rows(api, m); len(rows) != 0 {
			t.Errorf("api has no setup line, yet %s queued %v", m, phases(rows))
		}
	}
}
