package main

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// watch opens task.watch and delivers its lines until the test ends.
func watch(t *testing.T, ctx context.Context, s *link.Session) <-chan wire.TaskWatchLine {
	t.Helper()
	st, err := s.Open(ctx, wire.KindTaskWatch, wire.TaskWatch{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := make(chan wire.TaskWatchLine, 64)
	go func() {
		defer close(lines)
		for {
			var l wire.TaskWatchLine
			if st.Recv(&l) != nil {
				return
			}
			lines <- l
		}
	}()
	return lines
}

// await reads lines until one matches, failing the test if the stream ends or ctx does first.
func await(t *testing.T, ctx context.Context, lines <-chan wire.TaskWatchLine, what string, match func(wire.TaskWatchLine) bool) wire.TaskWatchLine {
	t.Helper()
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("the watch ended before %s", what)
			}
			if match(l) {
				return l
			}
		case <-ctx.Done():
			t.Fatalf("no line for %s", what)
		}
	}
}

func sessionIs(task, state string) func(wire.TaskWatchLine) bool {
	return func(l wire.TaskWatchLine) bool {
		return l.Task == task && l.Part == runner.SessionPart && l.State == state
	}
}

func partIs(task, part, state string) func(wire.TaskWatchLine) bool {
	return func(l wire.TaskWatchLine) bool { return l.Task == task && l.Part == part && l.State == state }
}
