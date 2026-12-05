package warm_test

import (
	"context"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

// linkingMachine is one machine row whose layout its runner's link fills in.
type linkingMachine struct {
	mu sync.Mutex
	m  domain.Machine
}

func (l *linkingMachine) Machines(context.Context) ([]domain.Machine, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return []domain.Machine{l.m}, nil
}

func (l *linkingMachine) link(layout domain.MachineLayout) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.m.Layout = layout
}

func TestOnDeployAMachineGetsNoWarmBuildUntilItsRunnerLinksAndThenOneInItsTree(t *testing.T) {
	r := newRig(t)
	r.svc.Wait()
	r.mem.Ran(shop, "m1", r.clock.Now())
	m := &linkingMachine{m: domain.Machine{ID: "m1", PubKey: []byte("k"), Holder: "replica", HeardAt: r.clock.Now(), BoxImage: "box@sha256:1", BoxContent: boxContent}}
	r.svc = warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop}, Machines: m, Clock: r.clock, BoxImage: "box@sha256:1"})
	r.svc.Start(t.Context())
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Fatalf("the sweep at start queued %+v for a machine whose layout is not known yet", rows)
	}
	m.link(domain.MachineLayoutPerRepo)
	r.svc.Soon()
	rows := r.rows(shop, "m1")
	if len(rows) != 1 || rows[0].Dir != "shop-web" {
		t.Fatalf("after the runner linked at the per-repo layout the machine has %+v, want one build in shop-web", rows)
	}
}
