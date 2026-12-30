package store

import (
	"context"
	"crypto/sha256"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func linkedMachine(t *testing.T, s *Store, id domain.RunnerID) int64 {
	t.Helper()
	ctx := context.Background()
	sum := sha256.Sum256([]byte("tok-" + string(id)))
	hash := sum[:]
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	if err := s.AddMachine(ctx, domain.MachineAdd{ID: id, EnrolledBy: "ann", JoinHash: hash, JoinExpiresAt: now.Add(time.Hour), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.JoinMachine(ctx, domain.MachineJoin{ID: id, JoinHash: hash, Name: "host-" + string(id), PubKey: []byte("key"), At: now}); err != nil {
		t.Fatal(err)
	}
	gen, err := s.Linked(ctx, id, "test", "replica-1", now)
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

func roomOn(t *testing.T, s *Store, id domain.RunnerID) *domain.Room {
	t.Helper()
	m, err := s.Machine(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m.Room
}

func TestAMachineRowGivesBackEveryFieldOfTheRoomItWasWritten(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	gen := linkedMachine(t, s, "m1")
	if got := roomOn(t, s, "m1"); got != nil {
		t.Fatalf("a machine no pass stored for has the room %+v, want none", got)
	}
	want := domain.Room{
		Slots: 4, Free: 1, Holders: []domain.TaskID{"t1", "t2"}, Wake: &domain.QueuedTask{ID: "t3", Slots: 2},
		Updating: true, Draining: true, Proto: 9, Typed: true,
	}
	if ok, err := s.NoteRoom(context.Background(), "m1", gen, &want); err != nil || !ok {
		t.Fatalf("NoteRoom = %v, %v; want true", ok, err)
	}
	got := roomOn(t, s, "m1")
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("the row gives back %+v, want %+v", got, want)
	}
	all, err := s.Machines(context.Background())
	if err != nil || len(all) != 1 || all[0].Room == nil || !reflect.DeepEqual(*all[0].Room, want) {
		t.Errorf("Machines read %+v, %v; want the same room", all, err)
	}
}

func TestANilRoomClearsTheRoomOfTheRow(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	gen := linkedMachine(t, s, "m1")
	ctx := context.Background()
	if _, err := s.NoteRoom(ctx, "m1", gen, &domain.Room{Slots: 2, Free: 2}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.NoteRoom(ctx, "m1", gen, nil); err != nil || !ok {
		t.Fatalf("clearing = %v, %v; want true", ok, err)
	}
	if got := roomOn(t, s, "m1"); got != nil {
		t.Errorf("after a clear the row has the room %+v, want none", got)
	}
}

func TestAnOlderLinkWritesNoRoomAndClearsNone(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	old := linkedMachine(t, s, "m1")
	ctx := context.Background()
	newer, err := s.Linked(ctx, "m1", "test", "replica-2", time.Now())
	if err != nil || newer == old {
		t.Fatalf("second link: %d, %v", newer, err)
	}
	kept := domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"t1"}}
	if ok, err := s.NoteRoom(ctx, "m1", newer, &kept); err != nil || !ok {
		t.Fatalf("the newer link wrote %v, %v; want true", ok, err)
	}
	if ok, err := s.NoteRoom(ctx, "m1", old, &domain.Room{Slots: 9}); err != nil || ok {
		t.Errorf("the older link's write = %v, %v; want false", ok, err)
	}
	if ok, err := s.NoteRoom(ctx, "m1", old, nil); err != nil || ok {
		t.Errorf("the older link's clear = %v, %v; want false", ok, err)
	}
	if got := roomOn(t, s, "m1"); got == nil || !reflect.DeepEqual(*got, kept) {
		t.Errorf("the row has %+v after the older link wrote, want %+v", got, kept)
	}
}

func TestARowWrittenWithAFieldThisBuildDoesNotKnowStillReads(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	linkedMachine(t, s, "m1")
	doc := `{"slots": 3, "free": 2, "holders": ["t1"], "wake": {"id": "t2", "slots": 2, "since": "2026-12-24"}, "proto": 7, "queue_depth": 5}`
	if _, err := s.pool.Exec(context.Background(), "UPDATE machines SET room = $2::jsonb WHERE id = $1", "m1", doc); err != nil {
		t.Fatal(err)
	}
	want := domain.Room{Slots: 3, Free: 2, Holders: []domain.TaskID{"t1"}, Wake: &domain.QueuedTask{ID: "t2", Slots: 2}, Proto: 7}
	if got := roomOn(t, s, "m1"); got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("the row with an extra field gives %+v, want %+v", got, want)
	}
}
