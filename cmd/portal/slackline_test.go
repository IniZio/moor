package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// linesRig is a card rig whose replicas edit a thread's status at each move of its task, as the portal does.
func linesRig(t *testing.T) *slackRig {
	t.Helper()
	r := cardRig(t)
	r.lines = true
	return r
}

// watch has p edit its tasks' statuses at their ends alone, or as the portal does at each move.
func (p *slackReplica) watch(lines bool) {
	if lines {
		watchTasks(p.tasks, p.ends)
		return
	}
	p.tasks.NotifyMoved(p.ends.moved)
}

// lineOf is the thread's status as Slack shows it once the edits the replica made have landed.
func (w *wakeRig) lineOf() string {
	w.t.Helper()
	w.p.ends.wait()
	msg, ok := w.fake.Message(shopChan, w.bots()[0].TS)
	if !ok {
		w.t.Fatal("the thread has no status")
	}
	return msg.Text
}

// statusWith is the status line of a live task Kai started in #shop that says words, whose key it runs on and what it
// may do: every edit says the same facts as the first post.
func statusWith(words string, id domain.TaskID) string {
	return "*shop-web* · Fix the login copy · " + words + " · runs on Kai's key · may read and push · <https://moor.test/tasks/" + string(id) + "|Open in moor>"
}

// A task that waits for a machine slot says so in its thread, and says Running as it moves, in the one message the
// thread keeps. The line gives no count of the tasks ahead, which no edit would keep true as they are taken.
func TestAThreadsStatusSaysItWaitsForASlot(t *testing.T) {
	t.Parallel()
	r := linesRig(t)
	p := linkedReplica(t, r)
	first := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	second := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	one, _ := p.thread(t, shopChan+"/"+first.TS)
	two, _ := p.thread(t, shopChan+"/"+second.TS)
	posted := r.bots()
	if len(posted) != 2 {
		t.Fatalf("posted %+v, want one status for each thread", posted)
	}
	t.Logf("task %s queued first: %q", one.Task, posted[0].Text)
	t.Logf("task %s queued second: %q", two.Task, posted[1].Text)
	if want := watched("*shop-web* · Fix the login copy · Waiting for a free machine slot · runs on Kai's key · may read and push · <https://moor.test/tasks/"+string(one.Task)+"|Open in moor>", one.Task); posted[0].Text != want {
		t.Errorf("first status %q, want %q", posted[0].Text, want)
	}
	if want := watched("*shop-web* · Fix the login copy · Waiting for a free machine slot · runs on Kai's key · may read and push · <https://moor.test/tasks/"+string(two.Task)+"|Open in moor>", two.Task); posted[1].Text != want {
		t.Errorf("second status %q, want %q", posted[1].Text, want)
	}
	queued, err := p.db.Load(context.Background(), one.Task)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := p.tasks.Report(context.Background(), one.Task, rep); err != nil {
			t.Fatal(err)
		}
	}
	p.ends.wait()
	got, _ := r.fake.Message(shopChan, posted[0].TS)
	t.Logf("task %s taken by a machine: %q", one.Task, got.Text)
	if want := statusWith("Running", one.Task); got.Text != want || r.posts() != 2 {
		t.Errorf("status %q after %d posts, want %q after the two posts and edits only", got.Text, r.posts(), want)
	}
	staleEditIsCorrected(t, r, p, queued, posted[0].TS)
}

// An edit made from a task as it queued, which reaches Slack after the edits of its moves, leaves the line of the newest
// state: the edit reads the task again and writes once more.
func staleEditIsCorrected(t *testing.T, r *slackRig, p *slackReplica, queued domain.Task, ts string) {
	t.Helper()
	p.ends.edit(context.Background(), queued)
	p.ends.wait()
	got, _ := r.fake.Message(shopChan, ts)
	if want := statusWith("Running", queued.ID); got.Text != want {
		t.Errorf("status %q after an edit made from the task as it queued, want %q", got.Text, want)
	}
}

// The line follows a thread's task from running to idle, to its slot given up, and back to running: each step is one edit
// of the one message, and none is a post.
func TestAThreadsStatusFollowsItsTaskThroughIdleAndASlotGivenUp(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	steps := []struct {
		name  string
		do    func()
		words string
	}{
		{"its machine took it", func() {}, "Running"},
		{"its agent's turn ended", func() { w.turnEnds(1) }, "Idle: reply here to continue"},
		{"ten idle minutes", func() { w.clock.Advance(domain.ParkAfter); w.sweep() }, "Idle: its Boxes are stopped, and a reply here starts them again"},
		{"a person's line", func() { w.say(0, "and the header") }, "Waiting for a free machine slot to carry on"},
		{"its slot came back", func() { w.report(task.Report{Kind: task.SlotBack, Run: 1, Runner: "r1"}) }, "Running"},
	}
	for _, s := range steps {
		was := w.updates()
		s.do()
		line := w.lineOf()
		t.Logf("%s: %q", s.name, line)
		if want := statusWith(s.words, w.id); line != want || w.posts() != 1 || (s.name != steps[0].name && w.updates() == was) {
			t.Errorf("%s: status %q after %d posts and %d edits, want %q by an edit, not a post", s.name, line, w.posts(), w.updates(), want)
		}
	}
}

// A task that asks a person says it needs them, once its slot is given up that its Boxes are stopped and an answer
// starts them again, once answered that it waits for its slot, and Running once the slot is back.
func TestAThreadsStatusSaysItNeedsAnAnswerAndWhenItsBoxesAreStopped(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	w.lineOf()
	if _, err := w.p.tasks.Asked(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	asked := w.lineOf()
	w.turnEnds(1)
	w.clock.Advance(domain.ParkAfter)
	w.sweep()
	parked := w.lineOf()
	t.Logf("asked: %q", asked)
	t.Logf("asked, then ten minutes with no answer: %q", parked)
	if want := statusWith("Needs you", w.id); asked != want {
		t.Errorf("asked: status %q, want %q", asked, want)
	}
	if want := statusWith("Needs you. Its Boxes are stopped, and an answer starts them again", w.id); parked != want || w.posts() != 1 {
		t.Errorf("parked: status %q after %d posts, want %q", parked, w.posts(), want)
	}
	if _, err := w.p.tasks.Answered(context.Background(), w.id, "kai@example.com", 0); err != nil {
		t.Fatal(err)
	}
	answered := w.lineOf()
	t.Logf("parked, then answered: %q", answered)
	if want := statusWith("Waiting for a free machine slot to carry on", w.id); answered != want {
		t.Errorf("answered: status %q, want %q", answered, want)
	}
	w.report(task.Report{Kind: task.SlotBack, Run: 1, Runner: "r1"})
	back := w.lineOf()
	t.Logf("answered, then its slot came back: %q", back)
	if want := statusWith("Running", w.id); back != want || w.posts() != 1 {
		t.Errorf("slot back: status %q after %d posts, want %q", back, w.posts(), want)
	}
}

// The line says whose key the task runs on in its first post and in every edit while it lives, as an idle task after
// one turn; its end says how it ended and no key, as before.
func TestAThreadsStatusKeepsWhoseKeyUntilItsTaskEnds(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	// The text the status was posted with: the rig's machine reports edit the message off the test meanwhile.
	first := w.fake.CallsTo("chat.postMessage")[0].Str("text")
	w.turnEnds(1)
	idle := w.lineOf()
	if _, err := w.p.tasks.End(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	ended := w.lineOf()
	t.Logf("first post: %q", first)
	t.Logf("one turn, idle: %q", idle)
	t.Logf("ended: %q", ended)
	if want := watched(statusWith("Waiting for a free machine slot", w.id), w.id); first != want {
		t.Errorf("first post %q, want %q", first, want)
	}
	if want := statusWith("Idle: reply here to continue", w.id); idle != want {
		t.Errorf("idle %q, want %q", idle, want)
	}
	if want := "*shop-web* · Fix the login copy · done · <https://moor.test/tasks/" + string(w.id) + "|Open in moor>"; ended != want {
		t.Errorf("ended %q, want %q", ended, want)
	}
}

// A task whose model host reached its usage limit says so in its thread, until when and what a person can do, and goes back
// to running once the limit clears.
func TestAThreadsStatusSaysTheUsageLimitAndWhenItResets(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	w.lineOf()
	before := w.updates()
	until := time.Now().Add(90 * time.Minute).Truncate(time.Second)
	if _, err := w.p.tasks.ModelLimit(context.Background(), w.p.db, w.id, task.Limit{Host: "api.anthropic.com", Until: until}); err != nil {
		t.Fatal(err)
	}
	clock := until.UTC().Format("15:04")
	if until.UTC().Format(time.DateOnly) != time.Now().UTC().Format(time.DateOnly) {
		clock = until.UTC().Format("2 Jan 15:04")
	}
	line := w.lineOf()
	t.Logf("usage limit until %s: %q", clock, line)
	if want := statusWith("The agent reached its usage limit until "+clock+" UTC. Reply here after that time to continue", w.id); line != want || w.updates() != before+1 {
		t.Errorf("status %q after %d edits, want %q after %d", line, w.updates(), want, before+1)
	}
	if _, err := w.p.tasks.ModelLimit(context.Background(), w.p.db, w.id, task.Limit{Host: "api.anthropic.com", Until: until}); err != nil {
		t.Fatal(err)
	}
	if w.lineOf(); w.updates() != before+1 {
		t.Errorf("%d edits after the same limit heard again, want still %d", w.updates(), before+1)
	}
	if _, err := w.p.tasks.ModelLimit(context.Background(), w.p.db, w.id, task.Limit{Cleared: true}); err != nil {
		t.Fatal(err)
	}
	line = w.lineOf()
	t.Logf("usage limit cleared: %q", line)
	if want := statusWith("Running", w.id); !strings.HasPrefix(line, "*shop-web*") || line != want {
		t.Errorf("status %q after the limit cleared, want %q", line, want)
	}
}

// heldReread is a store of statuses whose next load, once armed, is read and then held until gate closes: an edit's
// reading of its task after its own edit, made before the task moves on and answered after.
type heldReread struct {
	statusStore
	armed atomic.Bool
	read  chan struct{}
	gate  chan struct{}
}

func (h *heldReread) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := h.statusStore.Load(ctx, id)
	if h.armed.CompareAndSwap(true, false) {
		close(h.read)
		<-h.gate
	}
	return t, err //nolint:wrapcheck // a test fake
}

// An edit made from a task as it ran reads the task after its edit and finds it idle, and the task ends before that
// correction reaches Slack, whose edit lands first. The stale edit reads the task again after its correction, so the
// thread says done and not idle.
func TestAThreadsStatusCorrectedFromAReadingTheTaskMovedOnSinceSaysItsEnd(t *testing.T) {
	t.Parallel()
	r := linesRig(t)
	held := &heldReread{read: make(chan struct{}), gate: make(chan struct{})}
	r.statusWrap = func(s statusStore) statusStore { held.statusStore = s; return held }
	w := newWakeRigOn(t, r)
	w.lineOf()
	running, err := w.p.db.Load(context.Background(), w.id)
	if err != nil {
		t.Fatal(err)
	}
	w.turnEnds(1)
	w.lineOf()
	held.armed.Store(true)
	w.p.ends.edit(context.Background(), running)
	<-held.read
	if _, err := w.p.tasks.End(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	ended := "*shop-web* · Fix the login copy · done · <https://moor.test/tasks/" + string(w.id) + "|Open in moor>"
	eventually(t, "the end's edit", func() bool { msg, _ := w.fake.Message(shopChan, w.bots()[0].TS); return msg.Text == ended })
	close(held.gate)
	line := w.lineOf()
	t.Logf("an edit from the running task, corrected from its idle reading after the task ended: %q", line)
	if line != ended {
		t.Errorf("status %q, want %q", line, ended)
	}
}
