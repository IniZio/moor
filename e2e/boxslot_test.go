package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// boxesUp counts the running Box containers of the tasks of prefix.
func boxesUp(t *testing.T, prefix string) int {
	t.Helper()
	names := docker(t, "ps", "--format", "{{.Names}}", "--filter", "name="+prefix)
	return len(slices.DeleteFunc(names, func(n string) bool { return !strings.HasSuffix(n, "-box") && !strings.Contains(n, "-box-") }))
}

func waitingFor(t *testing.T, pt *portal, id domain.TaskID) (reason, text string) {
	t.Helper()
	var snap struct {
		Task struct {
			WaitingFor struct{ Reason, Text string } `json:"waiting_for"`
		} `json:"task"`
	}
	pt.call(t, "GET", "/api/tasks/"+string(id), nil, &snap)
	return snap.Task.WaitingFor.Reason, snap.Task.WaitingFor.Text
}

// pageSaysHolder waits until the page of the task id says its Box waits, and for the slot of holder.
func (r *waitRig) pageSaysHolder(t *testing.T, id, holder domain.TaskID) {
	t.Helper()
	var text string
	eventually(t, 30*time.Second, "the task page says what it waits for", func() bool {
		var reason string
		reason, text = waitingFor(t, r.pt, id)
		return reason == string(domain.WaitBoxSlot)
	})
	if !strings.Contains(text, "#"+string(holder)) {
		t.Errorf("the page says %q, want the task that holds the slot named", text)
	}
	t.Logf("the page says %q", text)
}

// oneBoxFor fails the test when for d another number of Boxes than one runs, or the next one no longer waits.
func (r *waitRig) oneBoxFor(t *testing.T, d time.Duration, waits func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if n := boxesUp(t, r.prefix); n != 1 || !waits() {
			t.Fatalf("%d Boxes run after the restart and the second waits: %v, want one and true", n, waits())
		}
	}
}

// On a host of one slot three tasks run at once while none has a Box. The first Box takes the slot, the second task's
// Box waits for it across a restart of the portal, and starts by itself once the first task ends.
func TestTasksRunBesideOneBoxAndTheNextBoxWaitsAcrossAPortalRestart(t *testing.T) {
	r := newWaitRig(t)
	ids := []domain.TaskID{r.run(t), r.run(t), r.run(t)}
	cancelAll := func() {
		for _, id := range ids {
			_, _ = r.svc.Cancel(context.Background(), id)
		}
		waitFor(2*time.Minute, func() bool { return len(remaining(t, r.prefix)) == 0 })
	}
	t.Cleanup(cancelAll)
	desk := func(id domain.TaskID) string { return r.prefix + "-" + string(id) + "-desk" }
	startMain := call("box_start", map[string]any{"name": "main"})
	first := playTools(t, desk(ids[0]), startMain+held, 1)
	wantText(t, "the first box_start", first[0], "^main ready in ")

	second := desk(ids[1])
	deskWrite(t, second, "/desk/script", startMain+held)
	deskWrite(t, second, "/desk/go", "")
	queued := func() bool {
		rows := boxRows(t, r.db, ids[1])
		return len(rows) > 0 && rows[len(rows)-1] == domain.BoxQueued
	}
	eventually(t, time.Minute, "the second task's Box waiting", queued)
	r.pageSaysHolder(t, ids[1], ids[0])

	r.pt.p.stop(t)
	r.pt.start(t)
	t.Cleanup(cancelAll)
	eventually(t, time.Minute, "the machine linked again", func() bool { return machineState(t, r.pt, string(r.machine)) == "linked" })
	r.oneBoxFor(t, 5*time.Second, queued)
	_, err := r.svc.Cancel(context.Background(), ids[0])
	must(t, err)
	eventually(t, 3*time.Minute, "the second task's Box ready", func() bool {
		if n := boxesUp(t, r.prefix); n > 1 {
			t.Fatalf("%d Boxes run on a host of one slot", n)
		}
		return slices.Contains(boxRows(t, r.db, ids[1]), domain.BoxReady)
	})
	told := answers(playOut(t, second))
	if len(told) != 1 {
		t.Fatalf("the agent's box_start answered %+v as the portal stopped, want one answer", told)
	}
	wantText(t, "box_start as the portal stopped", told[0], "waits for a free slot")
	again := callTool(t, mcpEndpoint(r.pt, ids[1]), taskToken(t, ids[1]), "box_start", map[string]any{"name": "main"})
	wantText(t, "box_start once the Box is up", answer{text: again}, "^main (already running|ready in)")
	t.Logf("box_start answered %+v, then %q; the Box rows are %v", told, again, boxRows(t, r.db, ids[1]))
	for _, id := range ids {
		_, err := r.svc.Cancel(context.Background(), id)
		must(t, err)
	}
	eventually(t, 2*time.Minute, "the tasks' containers, networks and volumes removed", func() bool { return len(remaining(t, r.prefix)) == 0 })
}
