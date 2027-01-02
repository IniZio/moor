package storetest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func startCommand(t *testing.T, s BoxStore, key domain.TaskID, n int, after time.Duration) domain.BoxCommand {
	t.Helper()
	c := domain.BoxCommand{N: n, By: "kai", Client: "claude-code", Command: "go test ./...", StartedAt: boxAt.Add(after)}
	if err := s.StartBoxCommand(context.Background(), key, c); err != nil {
		t.Fatal(err)
	}
	c.Phase = domain.CommandRunning
	return c
}

func endCommand(t *testing.T, s BoxStore, key domain.TaskID, n, code int, after time.Duration) {
	t.Helper()
	if err := s.EndBoxCommand(context.Background(), domain.BoxExec{Key: key, N: n}, domain.CommandEnded, code, boxAt.Add(after)); err != nil {
		t.Fatal(err)
	}
}

func boxCommandEnds(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := runningBox(t, s, "api")
	want := startCommand(t, s, b.Key, 4, 0)
	read := func(what string, want ...domain.BoxCommand) {
		t.Helper()
		if got, err := s.BoxCommands(ctx, b.Key); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s the Box lists %+v, %v, want %+v", what, got, err, want)
		}
	}
	read("with a command started", want)
	endCommand(t, s, b.Key, 4, 2, time.Minute)
	endCommand(t, s, b.Key, 4, 0, time.Hour)
	endCommand(t, s, b.Key, 5, 0, time.Hour)
	want.Phase, want.Code, want.EndedAt = domain.CommandEnded, 2, boxAt.Add(time.Minute)
	read("after two ends and one of a command never kept", want)
	again := startCommand(t, s, b.Key, 4, 2*time.Hour)
	read("with its number used again", again)
	if err := s.StartBoxCommand(ctx, "box-999", again); err == nil {
		t.Error("a command of a missing Box was kept")
	}
	if err := s.DeleteBox(ctx, b.Key); err != nil && !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a Box with a command is not deleted: %v", err)
	}
}

func boxCommandsKept(t *testing.T, s BoxStore) {
	b := runningBox(t, s, "api")
	startCommand(t, s, b.Key, 1, 0)
	last := domain.KeptBoxCommands + 5
	for n := 2; n <= last; n++ {
		startCommand(t, s, b.Key, n, time.Duration(n)*time.Minute)
		endCommand(t, s, b.Key, n, 0, time.Duration(n)*time.Minute)
	}
	got, err := s.BoxCommands(context.Background(), b.Key)
	if err != nil || len(got) != domain.KeptBoxCommands+1 || got[0].N != last || got[len(got)-1].N != 1 {
		t.Fatalf("the Box lists %d commands, %v: %+v, want the newest %d and the one that runs", len(got), err, got, domain.KeptBoxCommands)
	}
}

func boxesUsed(t *testing.T, s BoxStore) {
	ctx := context.Background()
	a, b, idle := runningBox(t, s, "a"), runningBox(t, s, "b"), runningBox(t, s, "idle")
	startCommand(t, s, a.Key, 1, 0)
	startCommand(t, s, a.Key, 2, time.Hour)
	endCommand(t, s, a.Key, 2, 0, time.Hour)
	startCommand(t, s, b.Key, 1, time.Hour)
	endCommand(t, s, b.Key, 1, 0, time.Hour)
	startCommand(t, s, idle.Key, 1, 0)
	endCommand(t, s, idle.Key, 1, 0, time.Minute)
	got, err := s.BoxesUsed(ctx, boxAt.Add(time.Hour))
	if err != nil || len(got) != 2 || got[a.Key].N != 1 || got[b.Key].N != 1 {
		t.Errorf("the Boxes used are %+v, %v, want the running command of a and the last of b", got, err)
	}
	for before, want := range map[time.Time][]domain.BoxExec{boxAt: nil, boxAt.Add(time.Second): {{Key: a.Key, N: 1}}} {
		if left, err := s.UnendedBoxCommands(ctx, "m1", before); err != nil || !slices.Equal(left, want) {
			t.Errorf("started before %v and not ended: %+v, %v, want %+v", before, left, err, want)
		}
	}
	if err := s.MoveBox(ctx, a.Key, domain.HeldBoxRunning, domain.HeldBoxAsleep, "", boxAt); err != nil {
		t.Fatal(err)
	}
	if left, err := s.UnendedBoxCommands(ctx, "m1", boxAt.Add(time.Hour)); err != nil || len(left) != 0 {
		t.Errorf("an asleep Box's command is listed: %+v, %v", left, err)
	}
}
