package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestQueuedWaitWithNoLiveMachineSaysWhatAWaitingTaskWaitsFor(t *testing.T) {
	now := time.Date(2026, 11, 28, 11, 42, 0, 0, time.UTC)
	fresh := now.Add(-time.Second)
	drained := domain.Machine{ID: "d1", PubKey: []byte("k"), HeardAt: fresh, DrainingSince: now.Add(-time.Hour)}
	offline := domain.Machine{ID: "o1", PubKey: []byte("k"), HeardAt: now.Add(-time.Hour)}
	revoked := domain.Machine{ID: "x1", PubKey: []byte("k"), RevokedAt: now.Add(-time.Hour)}
	joining := domain.Machine{ID: "j1"}
	heard := func(id string, ago time.Duration) domain.Machine {
		return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), HeardAt: now.Add(-ago)}
	}
	reconnecting := func(id string) domain.Wait {
		return domain.Wait{Kind: domain.WaitReconnecting, Machines: []domain.RunnerID{domain.RunnerID(id)}}
	}
	for name, c := range map[string]struct {
		ms   []domain.Machine
		want domain.Wait
	}{
		"none linked":                    {[]domain.Machine{offline, revoked, joining}, domain.Wait{Kind: domain.WaitNoMachine}},
		"heard exactly a minute ago":     {[]domain.Machine{heard("h1", time.Minute)}, reconnecting("h1")},
		"heard 61 s ago":                 {[]domain.Machine{heard("h1", 61*time.Second)}, domain.Wait{Kind: domain.WaitNoMachine}},
		"revoked and heard 10 s ago":     {[]domain.Machine{{ID: "x2", PubKey: []byte("k"), RevokedAt: now.Add(-time.Hour), HeardAt: now.Add(-10 * time.Second)}}, domain.Wait{Kind: domain.WaitNoMachine}},
		"never linked":                   {[]domain.Machine{{ID: "n1", PubKey: []byte("k")}}, domain.Wait{Kind: domain.WaitNoMachine}},
		"still joining, heard":           {[]domain.Machine{{ID: "j2", HeardAt: now.Add(-10 * time.Second)}}, domain.Wait{Kind: domain.WaitNoMachine}},
		"the one heard last is named":    {[]domain.Machine{heard("h1", 40*time.Second), heard("h2", 20*time.Second)}, reconnecting("h2")},
		"the one heard last, listed 1st": {[]domain.Machine{heard("h2", 20*time.Second), heard("h1", 40*time.Second)}, reconnecting("h2")},
		"a stale one beside a heard one": {[]domain.Machine{offline, heard("h1", 50*time.Second)}, reconnecting("h1")},
		"draining beside reconnecting":   {[]domain.Machine{heard("h1", 5*time.Second), drained}, domain.Wait{Kind: domain.WaitDraining}},
		"draining beside offline":        {[]domain.Machine{offline, drained}, domain.Wait{Kind: domain.WaitDraining}},
	} {
		if got := domain.QueuedWait(c.ms, now, "t", 1, saying(nil)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
