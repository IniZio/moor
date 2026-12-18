package main

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/runner"
)

// A runner that holds many tasks clears each desk's stale viewers on the same link, so the time to relink does not
// grow with the number of tasks: each clear is a Docker round trip, and the link serves nothing until all are done.
func TestAdoptionClearsTheViewersOfManyTasksAtOnce(t *testing.T) {
	const tasks = 20
	g := newRig(t)
	for i := range tasks {
		id := "t" + strconv.Itoa(i)
		g.host.tasks[id] = runner.Held{Fence: startMsg(id, 1, 1).Fence}
	}
	var mu sync.Mutex
	var now, most, done int
	allDone := make(chan struct{})
	g.clear = func(ctx context.Context, _ string) error {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
		}
		mu.Lock()
		now--
		if done++; done == tasks {
			close(allDone)
		}
		mu.Unlock()
		return nil
	}
	_, stop := g.startFake()
	defer stop()
	select {
	case <-allDone:
	case <-g.ctx.Done():
		t.Fatal("the runner did not clear every task")
	}
	mu.Lock()
	defer mu.Unlock()
	if most < 2 {
		t.Fatalf("at most %d desks were cleared at once, want the clears to overlap", most)
	}
}
