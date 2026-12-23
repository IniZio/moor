package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestWaitOfSaysAHostShortOfSomethingHoldsTheTask(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	short := domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "engine-03 has under 2 processors free"}
	linked := func(id string, running int, s domain.HostShort) domain.Machine {
		return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), Holder: "r1", HeardAt: now.Add(-time.Second), Running: running, Short: s}
	}
	for name, c := range map[string]struct {
		ms   []domain.Machine
		want domain.Wait
	}{
		"a busy machine short of processors": {[]domain.Machine{linked("m1", 1, short)}, domain.Wait{Kind: domain.WaitHostShort, Machines: []domain.RunnerID{"m1"}}},
		"the same machine short of nothing":  {[]domain.Machine{linked("m1", 1, domain.HostShort{})}, domain.Wait{Kind: domain.WaitSlotsTaken, Busy: []domain.RunnerID{"m1"}}},
		"one short and one busy":             {[]domain.Machine{linked("m1", 1, domain.HostShort{}), linked("m2", 0, short)}, domain.Wait{Kind: domain.WaitHostShort, Machines: []domain.RunnerID{"m2"}}},
		"an idle machine short of nothing":   {[]domain.Machine{linked("m1", 0, domain.HostShort{})}, domain.Wait{}},
	} {
		if got := domain.WaitOf(c.ms, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
