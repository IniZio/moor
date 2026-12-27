package web

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// idleThread is a service over mem holding task 7, a chat thread's task whose agent ended turn 1 on r1.
func idleThread(t *testing.T, mem *tasktest.Memory, clock *tasktest.Clock) *task.Service {
	t.Helper()
	ctx := context.Background()
	svc := task.New(mem, clock, task.Config{TimeLimit: 4 * time.Hour, KeepWindow: 24 * time.Hour})
	in := task.StartInput{ID: "7", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann", InThread: true}
	if _, err := svc.StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}, {Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}} {
		if _, err := svc.Report(ctx, "7", r); err != nil {
			t.Fatal(err)
		}
	}
	return svc
}

// One key pressed in the web terminal of an idle thread runs it, as it may begin a turn. When the runner reports none,
// the thread is idle again with its park time once domain.TurnBeginsWithin passes, not running until its time limit.
func TestAKeyInTheTerminalOfAnIdleThreadThatBeginsNoTurnLeavesItIdle(t *testing.T) {
	ctx := context.Background()
	clock := tasktest.NewClock(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))
	mem := tasktest.NewMemory()
	svc := idleThread(t, mem, clock)
	s := &server{deps: Deps{Act: svc}}
	var session bytes.Buffer
	steered := false
	if err := s.pass(ctx, &session, "7", websocket.MessageBinary, []byte("/"), &steered); err != nil {
		t.Fatal(err)
	}
	load := func() domain.Task {
		got, err := mem.Load(ctx, "7")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := load(); got.State != domain.Running || session.Len() == 0 {
		t.Fatalf("after the key the task is %s with %d bytes typed, want running with the key typed", got.State, session.Len())
	}
	clock.Advance(domain.TurnBeginsWithin)
	if _, err := svc.TimeLimit(ctx, "7"); err != nil {
		t.Fatal(err)
	}
	if got := load(); !got.Idle() || got.HoldsNoSlot() || !got.IdleUntil.Equal(clock.Now().Add(domain.ParkAfter)) {
		t.Fatalf("once the time passed the task is %s awaits %q, park at %v; want idle with its slot, park at %v", got.State, got.Awaits, got.IdleUntil, clock.Now().Add(domain.ParkAfter))
	}
}
