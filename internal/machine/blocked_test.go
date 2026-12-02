package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func TestABlockedSessionLineNotesTheScreenAndTheNextReadyLineClearsIt(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.taskOn("t1")
	session := func(state, text string) {
		k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: state, Text: text})
	}
	session(wire.SessionBlocked, "Make auto mode your default permission mode?")
	if screen, held, err := task.CurrentBlock(ctx, k.mem, "t1"); err != nil || !held || screen != "Make auto mode your default permission mode?" {
		t.Fatalf("after the blocked line: held %v, screen %q, %v", held, screen, err)
	}
	session(wire.SessionIdle, "")
	if _, held, err := task.CurrentBlock(ctx, k.mem, "t1"); err != nil || held {
		t.Fatalf("after the ready line: held %v, %v", held, err)
	}
}
