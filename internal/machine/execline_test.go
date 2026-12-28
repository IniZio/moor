package machine

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// A portal skips a watch line of a part it does not act on, so a runner of a later protocol may send new parts to an
// older portal. The exec lines are such a part here: parsed, and dropped. A line taken for a Box part, a session line
// or a note would move the task, add events, or change the session the holding last heard.
func TestAnExecLineOrAPartThePortalDoesNotKnowChangesNothing(t *testing.T) {
	k := newKeepRig(t)
	ctx := context.Background()
	k.taskOn("t1")
	f := wire.Fence{Task: "t1", Run: 1}
	k.h.line(ctx, wire.TaskWatchLine{Fence: f, Part: wire.SessionPart, State: wire.SessionWorking, Turn: 1})
	before, state, notes, boxes := len(k.mem.Events("t1")), k.load("t1").State, k.noteTexts("t1"), k.boxStates("t1")
	heard := maps.Clone(k.h.sessions)
	for _, l := range []wire.TaskWatchLine{
		{Fence: f, Part: wire.ExecPart, State: wire.ExecRunning, Exec: &wire.WatchExec{Box: "web", N: 1}},
		{Fence: f, Part: wire.ExecPart, State: wire.ExecEnded, Code: 2, Exec: &wire.WatchExec{Box: "web", N: 1}, Text: "whatever a line holds"},
		{Fence: f, Part: wire.ExecPart, State: wire.ExecGone, Exec: &wire.WatchExec{Box: "main", N: 2}},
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
	if got := k.noteTexts("t1"); !slices.Equal(got, notes) {
		t.Fatalf("the lines changed the notes from %q to %q", notes, got)
	}
	if got := k.boxStates("t1"); !slices.Equal(got, boxes) {
		t.Fatalf("the lines changed the Box states from %q to %q", boxes, got)
	}
	if !maps.EqualFunc(k.h.sessions, heard, func(a, b wire.TaskWatchLine) bool { return a.State == b.State && a.Turn == b.Turn && a.Part == b.Part }) {
		t.Fatalf("the lines changed the session the holding heard from %+v to %+v", heard, k.h.sessions)
	}
}
