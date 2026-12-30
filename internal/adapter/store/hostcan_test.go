package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func canOn(t *testing.T, s *Store) *domain.HostFacts {
	t.Helper()
	m, err := s.Machine(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	return m.Can
}

func TestAHostRowGivesBackTheFactsItsRunnerReportedAndNoneBefore(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	gen := linkedMachine(t, s, "m1")
	if got := canOn(t, s); got != nil {
		t.Fatalf("a host no runner reported for has %+v, want none", got)
	}
	swap := uint64(3 << 30)
	want := domain.HostFacts{Rootless: true, KVM: true, KVMOpen: true, Tun: true, TunOpen: true, SwapFree: &swap, SwapFloor: 6 << 30, Processors: 4, CPUFloor: 2, UserManager: true}
	if ok, err := s.NoteCan(context.Background(), "m1", gen, &want); err != nil || !ok {
		t.Fatalf("NoteCan = %v, %v; want true", ok, err)
	}
	if got := canOn(t, s); got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("the row gives back %+v, want %+v", got, want)
	}
}

func TestAStaleLinkWritesNoFactsAndARunnerThatReportsNoneClearsThem(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx := context.Background()
	gen := linkedMachine(t, s, "m1")
	if ok, err := s.NoteCan(ctx, "m1", gen, &domain.HostFacts{KVM: true}); err != nil || !ok {
		t.Fatalf("NoteCan = %v, %v; want true", ok, err)
	}
	if ok, err := s.NoteCan(ctx, "m1", gen+1, &domain.HostFacts{}); err != nil || ok {
		t.Errorf("a link that lost the host wrote facts: %v, %v", ok, err)
	}
	if got := canOn(t, s); got == nil || !got.KVM {
		t.Errorf("a stale link changed the facts to %+v", got)
	}
	if ok, err := s.NoteCan(ctx, "m1", gen, nil); err != nil || !ok {
		t.Fatalf("NoteCan nil = %v, %v; want true", ok, err)
	}
	if got := canOn(t, s); got != nil {
		t.Errorf("a runner that reports none left %+v", got)
	}
}
