package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// A portal skips a watch line of a part it does not act on, so a runner of a later protocol may send new parts to an
// older portal. The exec lines are such a part here: parsed, and dropped.
func TestAnExecLineOrAPartThePortalDoesNotKnowChangesNothing(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.taskOn("t1")
	before, state := len(k.mem.Events("t1")), k.load("t1").State
	f := wire.Fence{Task: "t1", Run: 1}
	for _, l := range []wire.TaskWatchLine{
		{Fence: f, Part: wire.ExecPart, State: wire.ExecRunning, Exec: &wire.WatchExec{Box: "web", N: 1}},
		{Fence: f, Part: wire.ExecPart, State: wire.ExecEnded, Code: 2, Exec: &wire.WatchExec{Box: "web", N: 1}},
		{Fence: f, Part: "a-part-of-a-later-build", State: "whatever", Text: "anything"},
	} {
		k.h.line(ctx, l)
	}
	if after := k.mem.Events("t1"); len(after) != before {
		t.Fatalf("the lines added %d events, want none: %+v", len(after)-before, after[before:])
	}
	if got := k.load("t1").State; got != state {
		t.Fatalf("the lines moved the task from %s to %s", state, got)
	}
}
