package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestWaitOfSaysWhatAWaitingTaskWaitsFor(t *testing.T) {
	now := time.Date(2026, 11, 28, 11, 42, 0, 0, time.UTC)
	fresh := now.Add(-time.Second)
	linked := func(id string, running int) domain.Machine {
		return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), Holder: "r1", HeardAt: fresh, Running: running}
	}
	draining := domain.Machine{ID: "d1", PubKey: []byte("k"), Holder: "r1", HeardAt: fresh, DrainingSince: now.Add(-time.Hour)}
	offline := domain.Machine{ID: "o1", PubKey: []byte("k"), HeardAt: now.Add(-time.Hour)}
	revoked := domain.Machine{ID: "x1", PubKey: []byte("k"), RevokedAt: now.Add(-time.Hour)}
	joining := domain.Machine{ID: "j1"}
	for name, c := range map[string]struct {
		ms   []domain.Machine
		want domain.Wait
	}{
		"no machine at all":             {nil, domain.Wait{Kind: domain.WaitNoMachine}},
		"none linked":                   {[]domain.Machine{offline, revoked, joining}, domain.Wait{Kind: domain.WaitNoMachine}},
		"draining beside offline":       {[]domain.Machine{offline, draining}, domain.Wait{Kind: domain.WaitDraining}},
		"only draining":                 {[]domain.Machine{draining}, domain.Wait{Kind: domain.WaitDraining}},
		"the one slot is taken":         {[]domain.Machine{linked("m1", 1)}, domain.Wait{Kind: domain.WaitSlotsTaken, Busy: []domain.RunnerID{"m1"}}},
		"both are busy, one is offline": {[]domain.Machine{linked("m1", 1), offline, linked("m2", 2)}, domain.Wait{Kind: domain.WaitSlotsTaken, Busy: []domain.RunnerID{"m1", "m2"}}},
		"busy beside draining":          {[]domain.Machine{draining, linked("m1", 1)}, domain.Wait{Kind: domain.WaitSlotsTaken, Busy: []domain.RunnerID{"m1"}}},
		"a linked machine is idle":      {[]domain.Machine{linked("m1", 1), linked("m2", 0)}, domain.Wait{}},
	} {
		if got := domain.WaitOf(c.ms, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
