package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A line that is not the answer, to a task parked while it waits for a person, reaches the agent once its Box is awake:
// its first command, with no box_start, meets the server it started before the ask, the same process with its count one
// up, nothing is refused, and the ask stays open.
func TestALineToATaskParkedForAPersonFindsItsBoxAwake(t *testing.T) {
	r := newWaitRig(t)
	id := r.run(t)
	t.Cleanup(func() { r.cancelLeft(t, id, "") })
	desk := r.prefix + "-" + string(id) + "-desk"
	box := r.prefix + "-" + string(id) + "-box"
	run := func(cmd string) string { return call("box_exec", map[string]any{"name": "main", "command": cmd}) }
	got := playTools(t, desk, call("box_start", map[string]any{"name": "main"})+run(counterServe)+
		call("ask", map[string]any{"question": "Which greeting?"})+"wait check the count again\n"+run(counterAsk)+held, 3)
	pid, count := counterReply(t, got[1])
	eventually(t, time.Minute, "the task waiting for a person", taskIs(t, r.db, id, domain.Waiting))
	r.passParkTime(t, id)
	eventually(t, time.Minute, "the slot given up", func() bool { return r.load(t, id).GaveUpSlot() })
	eventually(t, time.Minute, "its Box asleep", func() bool { return slices.Contains(notePhases(t, r.db, id), domain.PhaseBoxAsleep) })
	r.wantPaused(t, id, box)

	r.pt.call(t, "POST", "/api/tasks/"+string(id)+"/input", map[string]string{"text": "check the count again"}, nil)
	standinWait(t, desk, 3*time.Minute, "the agent's command after the line", func() bool {
		got = answers(playOut(t, desk))
		return len(got) >= 4
	})
	if pid2, count2 := counterReply(t, got[3]); pid2 != pid || count2 != count+1 {
		t.Errorf("the server answered pid %s count %d before the ask and pid %s count %d after the line, want the same pid and the count one up", pid, count, pid2, count2)
	}
	if played := playOut(t, desk); slices.ContainsFunc(got, func(a answer) bool { return a.error }) || strings.Contains(played, "asleep") {
		t.Errorf("a call in the agent's record was refused:\n%s", played)
	}
	r.wantAwakeBeforeTheLine(t, id)
	asks, err := r.db.Asks(context.Background(), id)
	must(t, err)
	if st := r.load(t, id); !st.WaitsForPerson() || st.HoldsNoSlot() || len(asks) != 1 || !asks[0].Open() {
		t.Errorf("the task is %s awaiting %q with asks %+v, want it holding its slot with the ask open", st.State, st.Awaits, asks)
	}
	t.Logf("before the ask: %q; after the line: %q", got[1].text, got[3].text)
}
