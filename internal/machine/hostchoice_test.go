package machine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

type hosts struct {
	Store
	ms []domain.Machine
}

func (s hosts) Machines(context.Context) ([]domain.Machine, error) { return s.ms, nil }

func (k *keepRig) askFor(t *testing.T, id domain.TaskID, host domain.RunnerID) {
	t.Helper()
	in := task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann", Host: host}
	if _, err := k.svc.StartByPerson(context.Background(), in); err != nil {
		t.Fatal(err)
	}
}

func TestAHostTakesOnlyTheWorkThatMayStartOnIt(t *testing.T) {
	k := holdRig(t, 4)
	k.h.c.cfg.Store = hosts{k.h.c.cfg.Store, []domain.Machine{{ID: "r1"}, {ID: "r2", Default: true}}}
	k.askFor(t, "elsewhere", "r2")
	k.askFor(t, "unnamed", "")
	k.askFor(t, "here", "r1")
	k.place()
	if !k.link.started("here") || k.link.started("elsewhere") || k.link.started("unnamed") {
		t.Fatal("r1 should start the task that asks for it alone while r2 is the default")
	}
	if n := k.notes("unnamed", domain.PhaseQueuedForMachine); n != 0 {
		t.Errorf("r1 noted %d waits on a task it has no part in", n)
	}
	k.h.c.cfg.Store = hosts{k.h.c.cfg.Store, []domain.Machine{{ID: "r1"}, {ID: "r2"}}}
	k.place()
	if !k.link.started("unnamed") || k.link.started("elsewhere") {
		t.Error("with the default cleared r1 should start the unnamed task and still leave r2's")
	}
}

func TestABoxIsMadeOnTheHostAskedForElseTheDefaultAndAFullOneIsSaid(t *testing.T) {
	k, _ := makeRig(t, 1, wire.ProtoHeldBox)
	host := func(id domain.RunnerID, name string, free int) domain.Machine {
		return domain.Machine{ID: id, Name: name, PubKey: []byte{1}, Holder: "p1", HeardAt: k.clock.Now(), Room: &domain.Room{Slots: 4, Free: free, Taken: 4 - free, Proto: wire.ProtoHeldBox}}
	}
	roomy, small, full, away, gone := host("r1", "roomy", 4), host("r2", "small", 2), host("r3", "full", 0), host("r4", "away", 1), host("r5", "gone", 1)
	away.HeardAt = k.clock.Now().Add(-time.Hour)
	away.Holder, gone.RevokedAt, full.Room.Holders = "", k.clock.Now(), []domain.TaskID{"1"}
	make := func(def, asked domain.RunnerID) (domain.RunnerID, string) {
		ms := []domain.Machine{roomy, small, full, away, gone}
		for i := range ms {
			ms[i].Default = ms[i].ID == def
		}
		k.h.c.cfg.Store = hosts{k.h.c.cfg.Store, ms}
		b, err := k.h.c.MakeBoxFor(context.Background(), "kai", "", 0, domain.Repo{}, asked)
		var refused domain.BoxRefusal
		if err != nil && !errors.As(err, &refused) {
			t.Fatal(err)
		}
		return b.Host, string(refused)
	}
	for _, c := range []struct {
		def, asked, host domain.RunnerID
		why              string
	}{
		{"", "", "r1", ""},
		{"", "r2", "r2", ""},
		{"r2", "", "r2", ""},
		{"r2", "r1", "r1", ""},
		{"r3", "", "", "full has no free slot for Box box-5. full's 4 slots are held by 1 running task and 3 more running Boxes."},
		{"", "r4", "", "away is not linked. Box box-5 can be made once it has linked."},
		{"", "r5", "", "The host asked for was removed."},
	} {
		if host, why := make(c.def, c.asked); host != c.host || why != c.why {
			t.Errorf("default %q, asked %q: made on %q, %q; want %q, %q", c.def, c.asked, host, why, c.host, c.why)
		}
	}
}
