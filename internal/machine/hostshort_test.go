package machine

import (
	"context"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// shortStore keeps the shortage the machine row says, over the rig's store.
type shortStore struct {
	readStore
	mu    sync.Mutex
	short domain.HostShort
}

func (s *shortStore) NoteShort(_ context.Context, _ domain.RunnerID, short domain.HostShort) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.short = short
	return nil
}

func (s *shortStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	m, err := s.readStore.Machine(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	m.Short = s.short
	return m, err
}

// NoteShort keeps nothing, as the rig's machine row says no shortage.
func (readStore) NoteShort(context.Context, domain.RunnerID, domain.HostShort) error { return nil }

func (s *shortStore) row() domain.HostShort {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.short
}

func shortRig(t *testing.T) (*keepRig, *shortStore) {
	t.Helper()
	k := memRig(t)
	s := &shortStore{readStore: k.h.c.cfg.Store.(readStore)}
	k.h.c.cfg.Store = s
	return k, s
}

func TestTheMachineRowSaysItsHostIsShortOfProcessorsUntilItTakesTheTask(t *testing.T) {
	k, s := shortRig(t)
	k.link.cpu = procs(1.15)
	k.place()
	want := domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "r1 has under 2 processors free"}
	if got := s.row(); got != want {
		t.Fatalf("the row says %+v while the host is short of processors, want %+v", got, want)
	}
	k.link.cpu = procs(2)
	k.place()
	if got := s.row(); got != (domain.HostShort{}) {
		t.Fatalf("the row says %+v once the host has processors, want nothing", got)
	}
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("the task is %s, want running", got.State)
	}
}

func TestTheMachineRowSaysItsHostIsShortOfMemoryUntilItTakesTheTask(t *testing.T) {
	k, s := shortRig(t)
	k.link.mem = 2 << 30
	k.place()
	want := domain.HostShort{Phase: domain.PhaseLowMemory, Detail: "r1 has under 4 GiB available"}
	if got := s.row(); got != want {
		t.Fatalf("the row says %+v while the host is short of memory, want %+v", got, want)
	}
	k.link.mem = 8 << 30
	k.place()
	if got := s.row(); got != (domain.HostShort{}) {
		t.Fatalf("the row says %+v once the host has memory, want nothing", got)
	}
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("the task is %s, want running", got.State)
	}
}
