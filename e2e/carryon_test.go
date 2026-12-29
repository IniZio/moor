package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A line to a done task whose Box sleeps reaches the agent once the Box is awake: its first command, with no box_start,
// meets the server it started before the end, the same process with its count one up, and nothing is refused.
func TestALineThatCarriesADoneTaskOnFindsItsBoxAwake(t *testing.T) {
	r := newWaitRig(t)
	id := r.queue(t, "Count")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, r.db, id, domain.Running))
	t.Cleanup(func() { r.cancelLeft(t, id, "") })
	desk := r.prefix + "-" + string(id) + "-desk"
	box := r.prefix + "-" + string(id) + "-box"
	run := func(cmd string) string { return call("box_exec", map[string]any{"name": "main", "command": cmd}) }
	got := playTools(t, desk, call("box_start", map[string]any{"name": "main"})+run(counterServe)+
		"wait carry on with the count\n"+run(counterAsk)+held, 2)
	pid, count := counterReply(t, got[1])
	r.pt.call(t, "POST", "/api/tasks/"+string(id)+"/end", nil, nil)
	eventually(t, time.Minute, "the task done", taskIs(t, r.db, id, domain.Done))
	eventually(t, time.Minute, "its Box asleep", func() bool { return slices.Contains(notePhases(t, r.db, id), domain.PhaseBoxAsleep) })
	r.wantPaused(t, id, box)

	r.pt.call(t, "POST", "/api/tasks/"+string(id)+"/input", map[string]string{"text": "carry on with the count"}, nil)
	standinWait(t, desk, 3*time.Minute, "the carried-on agent's command", func() bool {
		got = answers(playOut(t, desk))
		return len(got) >= 3
	})
	if pid2, count2 := counterReply(t, got[2]); pid2 != pid || count2 != count+1 {
		t.Errorf("the server answered pid %s count %d before the end and pid %s count %d after the line, want the same pid and the count one up", pid, count, pid2, count2)
	}
	if played := playOut(t, desk); slices.ContainsFunc(got, func(a answer) bool { return a.error }) || strings.Contains(played, "asleep") {
		t.Errorf("a call in the agent's record was refused:\n%s", played)
	}
	r.wantAwakeBeforeTheLine(t, id)
	if st := r.load(t, id); st.State != domain.Running {
		t.Errorf("the carried-on task is %s, want running", st.State)
	}
	t.Logf("before the end: %q; after the line: %q", got[1].text, got[2].text)
}
