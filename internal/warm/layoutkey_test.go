package warm_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

func TestAWarmKeyNamesTheTreeTheMachinesRunnerBuildsIn(t *testing.T) {
	r := newRig(t)
	r.svc.Wait()
	machine := func(id domain.RunnerID, l domain.MachineLayout) domain.Machine {
		return domain.Machine{ID: id, PubKey: []byte("k"), Holder: "replica", HeardAt: r.clock.Now(), BoxImage: "box@sha256:1", BoxContent: boxContent, Layout: l}
	}
	ms := linkedMachines{machine("old", domain.MachineLayoutRoot), machine("new", domain.MachineLayoutPerRepo)}
	r.svc = warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop}, Machines: ms, Clock: r.clock, BoxImage: "box@sha256:1"})
	r.svc.Start(t.Context())
	r.svc.Wait()
	h, hr := r.forge.heads[shop], r.home.at[""]
	for id, dir := range map[domain.RunnerID]string{"old": "", "new": "shop-web"} {
		want := domain.WarmInputs{Repo: shop, Dir: dir, Files: h.Files, Patches: hr.Patches, Setup: hr.Setup, Box: boxContent}.Key()
		r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, id, true)
		if rows := r.rows(shop, id); len(rows) != 1 || rows[0].Key != want {
			t.Errorf("machine %s queued %+v, want one build keyed for the tree in %q", id, rows, dir)
		}
	}
}
