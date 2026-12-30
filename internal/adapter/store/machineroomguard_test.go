package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func refuses(t *testing.T, s *Store, gen int64, room *domain.Room, what string) {
	t.Helper()
	if ok, err := s.NoteRoom(context.Background(), "m1", gen, room); err != nil || ok {
		t.Errorf("the %s of a revoked machine = %v, %v; want false", what, ok, err)
	}
}

func TestARevokedMachineWritesNoRoomAndClearsNoneWithTheGenerationItsRowHolds(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	gen := linkedMachine(t, s, "m1")
	ctx := context.Background()
	kept := domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"t1"}}
	if ok, err := s.NoteRoom(ctx, "m1", gen, &kept); err != nil || !ok {
		t.Fatalf("the link wrote %v, %v; want true", ok, err)
	}
	if err := s.RevokeMachine(ctx, "m1", time.Now()); err != nil {
		t.Fatal(err)
	}
	m, err := s.Machine(ctx, "m1")
	if err != nil || m.LinkGen == gen {
		t.Fatalf("after the revoke the row holds generation %d, was %d, %v; want a newer one", m.LinkGen, gen, err)
	}
	refuses(t, s, m.LinkGen, &domain.Room{Slots: 9}, "write")
	refuses(t, s, m.LinkGen, nil, "clear")
	if got := roomOn(t, s, "m1"); got == nil || !reflect.DeepEqual(*got, kept) {
		t.Errorf("the revoked machine's row has %+v, want %+v", got, kept)
	}
}

func TestARowWithARoomThisBuildCannotReadGivesNoRoomAndTheMachineStillReads(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	linkedMachine(t, s, "m1")
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, "UPDATE machines SET room = $2::jsonb WHERE id = $1", "m1", `{"slots": "three", "free": 2}`); err != nil {
		t.Fatal(err)
	}
	m, err := s.Machine(ctx, "m1")
	if err != nil || m.ID != "m1" || m.Room != nil {
		t.Errorf("Machine read %+v, %v; want m1 with no room", m, err)
	}
	all, err := s.Machines(ctx)
	if err != nil || len(all) != 1 || all[0].Room != nil {
		t.Errorf("Machines read %+v, %v; want one machine with no room", all, err)
	}
}
