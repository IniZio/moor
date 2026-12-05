package warm_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

func TestATaskPicksOnlyAStateBuiltForTheTreeItsLayoutGives(t *testing.T) {
	r := newRig(t)
	r.svc.Wait()
	machine := func(id domain.RunnerID, l domain.MachineLayout) domain.Machine {
		return domain.Machine{ID: id, PubKey: []byte("k"), Holder: "replica", HeardAt: r.clock.Now(), BoxImage: "box@sha256:1", BoxContent: boxContent, Layout: l}
	}
	ms := linkedMachines{machine("m1", domain.MachineLayoutRoot), machine("m2", domain.MachineLayoutPerRepo)}
	r.svc = warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop}, Machines: ms, Clock: r.clock, BoxImage: "box@sha256:1"})
	r.svc.Start(t.Context())
	t.Cleanup(r.svc.Wait)
	ctx := context.Background()
	pick := func(l domain.Layout, m domain.RunnerID) *domain.WarmRow {
		t.Helper()
		p := r.svc.Pick(ctx, shop, l, m, true)
		r.svc.Wait()
		return p.Use
	}
	pick(domain.LayoutRoot, "m1")
	root := r.built("m1", "")
	if u := pick(domain.LayoutRoot, "m1"); u == nil || u.Key != root.Row.Key {
		t.Fatalf("a root task with a root-built state picked %+v, want %s", u, root.Row.Key[:6])
	}
	ms[0].Layout = domain.MachineLayoutPerRepo
	if u := pick(domain.LayoutPerRepo, "m1"); u != nil {
		t.Fatalf("a per-repo task with only a root-built state picked %s, want a cold start", u.Key[:6])
	}
	perRepo := r.built("m1", "")
	if u := pick(domain.LayoutPerRepo, "m1"); u == nil || u.Key != perRepo.Row.Key {
		t.Fatalf("a per-repo task with a per-repo state picked %+v, want %s", u, perRepo.Row.Key[:6])
	}
	pick(domain.LayoutPerRepo, "m2")
	r.built("m2", "")
	if u := pick(domain.LayoutRoot, "m2"); u != nil {
		t.Fatalf("a root task with only a per-repo state picked %s, want a cold start", u.Key[:6])
	}
}
