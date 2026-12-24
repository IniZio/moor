package machine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type failingNote struct {
	*roomStore
	fail atomic.Bool
}

func (s *failingNote) NoteRoom(ctx context.Context, id domain.RunnerID, gen int64, room *domain.Room) (bool, error) {
	if s.fail.Load() {
		return false, errors.New("the row is not writable")
	}
	return s.roomStore.NoteRoom(ctx, id, gen, room)
}

func TestAWriteOfTheRoomThatFailedIsTriedAgainOnTheNextPassThoughTheRoomIsTheOneKept(t *testing.T) {
	k, s := roomRig(t)
	flaky := &failingNote{roomStore: s}
	k.h.c.cfg.Store = flaky
	k.place()
	if got := s.written(); len(got) != 1 || got[0] == nil || got[0].Slots != 1 {
		t.Fatalf("the first pass stored %v, want the room of one slot", got)
	}
	flaky.fail.Store(true)
	k.h.slots = 2
	k.place()
	flaky.fail.Store(false)
	k.h.slots = 1
	k.place()
	got := s.written()
	if len(got) != 2 || got[1] == nil || !got[0].Same(*got[1]) {
		t.Errorf("the stored rooms are %v, want the room of one slot stored again after the write that failed", got)
	}
}
