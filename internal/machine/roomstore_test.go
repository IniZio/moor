package machine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type roomStore struct {
	readStore
	mu        sync.Mutex
	calls     []*domain.Room
	failTasks bool
}

func (s *roomStore) NoteRoom(_ context.Context, _ domain.RunnerID, _ int64, room *domain.Room) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, room)
	return true, nil
}

func (s *roomStore) TasksOn(ctx context.Context, id domain.RunnerID) ([]domain.Task, error) {
	s.mu.Lock()
	fail := s.failTasks
	s.mu.Unlock()
	if fail {
		return nil, errors.New("the tasks are not readable")
	}
	return s.readStore.TasksOn(ctx, id)
}

func (s *roomStore) TasksToType(ctx context.Context, id domain.RunnerID, _ time.Time, _ int) ([]domain.Task, error) {
	return s.TasksOn(ctx, id)
}

func (s *roomStore) failing(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failTasks = on
}

func (s *roomStore) written() []*domain.Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*domain.Room(nil), s.calls...)
}

func roomRig(t *testing.T) (*keepRig, *roomStore) {
	t.Helper()
	k := memRig(t)
	s := &roomStore{readStore: k.h.c.cfg.Store.(readStore)}
	k.h.c.cfg.Store = s
	return k, s
}

func TestATaskThePassClaimedIsAHolderInTheStoredRoomAndItsSlotsAreNotFree(t *testing.T) {
	k, s := roomRig(t)
	k.place()
	got := s.written()
	if len(got) != 1 || got[0] == nil {
		t.Fatalf("the pass stored %v, want one room", got)
	}
	if r := got[0]; r.Slots != 1 || r.Free != 0 || len(r.Holders) != 1 || r.Holders[0] != "t1" {
		t.Errorf("the stored room is %+v, want 1 slot, none free and t1 the holder", *r)
	}
}

func TestThePassStoresTheRoomOnlyWhenItChanged(t *testing.T) {
	k, s := roomRig(t)
	k.place()
	k.place()
	if n := len(s.written()); n != 1 {
		t.Fatalf("two passes with the same room stored it %d times, want once", n)
	}
	k.h.slots = 2
	k.place()
	got := s.written()
	if len(got) != 2 || got[1] == nil || got[1].Free != 1 {
		t.Errorf("after the runner grew a slot the stored rooms are %v, want a second one with 1 free", got)
	}
}

func TestTheFirstPassOfALinkStoresTheRoomWhateverTheRowHolds(t *testing.T) {
	k, s := roomRig(t)
	k.place()
	next := &holding{c: k.h.c, id: "r1", gen: 2, link: k.link, log: k.h.log, slots: 1, starting: map[domain.TaskID]bool{}}
	if err := next.place(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := s.written()
	if len(got) != 2 || got[1] == nil || !got[0].Same(*got[1]) {
		t.Errorf("the stored rooms are %v, want the newer link to store the same room again", got)
	}
}

func TestAPassThatFailsClearsTheRoomAndTheNextOneStoresItAgain(t *testing.T) {
	k, s := roomRig(t)
	k.place()
	s.failing(true)
	if err := k.h.place(context.Background()); err == nil {
		t.Fatal("the pass did not fail with unreadable tasks")
	}
	if got := s.written(); len(got) != 2 || got[1] != nil {
		t.Fatalf("the stored rooms are %v, want a clear after the failed pass", got)
	}
	s.failing(false)
	k.place()
	if got := s.written(); len(got) != 3 || got[2] == nil {
		t.Errorf("the stored rooms are %v, want the room stored again after the clear", got)
	}
}
