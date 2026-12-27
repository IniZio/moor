package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// running is a task Kai started in #shop, taken by a runner, and its status message.
func (r *slackRig) running(p *slackReplica) (domain.TaskID, slacktest.Message) {
	r.t.Helper()
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(r.t, shopChan+"/"+root.TS)
	ctx := context.Background()
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := p.tasks.Report(ctx, th.Task, rep); err != nil {
			r.t.Fatal(err)
		}
	}
	posted := r.bots()
	if len(posted) != 1 {
		r.t.Fatalf("posted %+v, want the status", posted)
	}
	return th.Task, posted[0]
}

// A task that ends edits its one status message once, in the word of how it ended, and posts nothing.
func TestAnEndedTaskEditsItsStatusOnceInTheWordOfItsEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ends := map[string]struct {
		word string
		end  func(p *slackReplica, id domain.TaskID) (task.Outcome, error)
	}{
		"done": {"done", func(p *slackReplica, id domain.TaskID) (task.Outcome, error) { return p.tasks.End(ctx, id) }},
		"failed": {"failed", func(p *slackReplica, id domain.TaskID) (task.Outcome, error) {
			return p.tasks.Report(ctx, id, task.Report{Kind: task.TurnEnded, Turn: 1, Run: 1, Runner: "r1", Text: "lost the connection"})
		}},
		"cancelled": {"stopped", func(p *slackReplica, id domain.TaskID) (task.Outcome, error) { return p.tasks.Cancel(ctx, id) }},
	}
	for name, c := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			endsInOneWord(t, c.word, c.end)
		})
	}
}

func endsInOneWord(t *testing.T, word string, end func(p *slackReplica, id domain.TaskID) (task.Outcome, error)) {
	t.Helper()
	r := cardRig(t)
	p := linkedReplica(t, r)
	id, status := r.running(p)
	if _, err := end(p, id); err != nil {
		t.Fatal(err)
	}
	p.ends.wait()
	got, _ := r.fake.Message(shopChan, status.TS)
	t.Logf("%s: %d chat.postMessage, %d chat.update, the message reads %q", word, r.posts(), r.updates(), got.Text)
	if want := statusLine(word, id); got.Text != want || r.posts() != 1 || r.updates() != 1 {
		t.Errorf("text %q, %d posts, %d edits, want the one message edited once to %q", got.Text, r.posts(), r.updates(), want)
	}
	_, _ = end(p, id)
	p.ends.wait()
	if r.updates() != 1 {
		t.Errorf("%d edits after a repeat of the end, want still one", r.updates())
	}
}

// Each end says the word the task page shows for it, Stopped for a task cancelled or replaced, with the link to the
// task: a task whose ask nobody answered did not fail, and says unanswered.
func TestEachEndSaysTheTaskPagesWord(t *testing.T) {
	t.Parallel()
	words := map[domain.State]string{
		domain.Done: "done", domain.Failed: "failed", domain.Unanswered: "unanswered", domain.Cancelled: "stopped", domain.Superseded: "stopped",
	}
	for state, word := range words {
		t.Run(state.String(), func(t *testing.T) {
			t.Parallel()
			r := cardRig(t)
			p := linkedReplica(t, r)
			id, status := r.running(p)
			ended, err := p.db.Load(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			ended.State = state
			p.ends.moved(context.Background(), ended, domain.Running)
			p.ends.wait()
			if got, _ := r.fake.Message(shopChan, status.TS); got.Text != statusLine(word, id) || r.updates() != 1 {
				t.Errorf("text %q, %d edits, want %q once", got.Text, r.updates(), statusLine(word, id))
			}
		})
	}
}

// An end while the Slack link is down still edits the status: chat.update needs the bot token alone, not the socket.
func TestAnEndWhileTheLinkIsDownEditsTheStatusOnce(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	id, status := r.running(p)
	r.fake.Revoke(slacktest.AppToken)
	r.fake.Disconnect("link_disabled")
	eventually(t, "the link noted down", func() bool {
		reason, _, err := p.db.SurfaceLink(context.Background(), "slack")
		return err == nil && reason != ""
	})
	if _, err := p.tasks.End(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	p.ends.wait()
	got, _ := r.fake.Message(shopChan, status.TS)
	t.Logf("an end with the link down: %d chat.update, the message reads %q", r.updates(), got.Text)
	if r.updates() != 1 || got.Text != statusLine("done", id) {
		t.Errorf("%d edits, text %q, want the one edit to %q", r.updates(), got.Text, statusLine("done", id))
	}
}

// A task that is still on, or moved between two live states, leaves its status as it is.
func TestATaskThatDoesNotEndLeavesItsStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	id, _ := r.running(p)
	running, err := p.db.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.ends.moved(context.Background(), running, domain.Queued)
	ended := running
	ended.State = domain.Done
	p.ends.moved(context.Background(), ended, domain.Done)
	p.ends.wait()
	if r.updates() != 0 {
		t.Errorf("%d edits, want none for a task that did not end", r.updates())
	}
}

// otherSurface records the tasks a second surface's editor was handed.
type otherSurface struct {
	mu    sync.Mutex
	tasks []domain.TaskID
}

func (o *otherSurface) Edit(_ context.Context, t domain.Task, _ endedThread) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.tasks = append(o.tasks, t.ID)
}

// The watcher hands a task that ended to the editor of its thread's surface, so another surface plugs in beside Slack
// without a watcher of its own.
func TestAnEndedTaskGoesToTheEditorOfItsThreadsSurfaceOnly(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	id, _ := r.running(p)
	other := &otherSurface{}
	find := func(_ context.Context, t domain.Task) (endedThread, bool, error) {
		return endedThread{key: domain.ThreadKey{Surface: "other", Ref: "x#1"}}, t.ID == id, nil
	}
	ends := &endEdits{find: find, editors: map[string]endEditor{"slack": p.status, "other": other}}
	ended, _ := p.db.Load(context.Background(), id)
	ended.State = domain.Done
	ends.moved(context.Background(), ended, domain.Running)
	ends.wait()
	if len(other.tasks) != 1 || other.tasks[0] != id || r.updates() != 0 {
		t.Errorf("the other editor got %v, Slack edited %d times, want the task to the other alone", other.tasks, r.updates())
	}
}

// A task that ends with no thread, as on every portal with no Slack, calls no one.
func TestAnEndedTaskWithNoThreadCallsNoOne(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := r.replica(nil)
	var looked atomic.Int32
	find := func(context.Context, domain.Task) (endedThread, bool, error) {
		looked.Add(1)
		return endedThread{}, false, nil
	}
	ends := &endEdits{find: find, editors: map[string]endEditor{"slack": p.status}}
	ends.moved(context.Background(), domain.Task{ID: "7", State: domain.Done}, domain.Running)
	ends.wait()
	if looked.Load() != 1 || len(r.fake.Calls()) != 0 {
		t.Errorf("%d lookups, %d calls, want the one lookup and no call", looked.Load(), len(r.fake.Calls()))
	}
}
