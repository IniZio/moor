package main

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// firstUpdate tells when the first chat.update leaves its replica, which is the status edit that loaded the task before
// it ended, and passes every call on.
type firstUpdate struct {
	http.RoundTripper
	once sync.Once
	sent chan struct{}
}

func (f *firstUpdate) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/chat.update") {
		f.once.Do(func() { close(f.sent) })
	}
	return f.RoundTripper.RoundTrip(r) //nolint:wrapcheck // the transport names the call
}

// watchUpdates has the replica's cards say when their first chat.update is sent.
func watchUpdates(p *slackReplica) *firstUpdate {
	w := &firstUpdate{RoundTripper: http.DefaultTransport, sent: make(chan struct{})}
	p.status.poster.HTTP = &http.Client{Timeout: slackTimeout, Transport: w}
	return w
}

// endBesideAHeldStatusEdit has Kai pick shop-api on the card, holds the status edit that makes at Slack once it has read the
// task, cancels the task through ender and has Slack take the end's edit before the held one. It gives the message and the
// task's id once every edit is done.
func endBesideAHeldStatusEdit(t *testing.T, r *slackRig, editor, ender *slackReplica) (slacktest.Message, domain.TaskID) {
	t.Helper()
	root, card := asked(t, r, editor)
	sent := watchUpdates(editor)
	release := r.fake.Hold("chat.update")
	t.Cleanup(release)
	r.pressCard(slackKai, card, slackAPI)
	editor.read()
	select {
	case <-sent.sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the status edit never reached Slack")
	}
	th, _ := editor.thread(t, bothChan+"/"+root.TS)
	if _, err := ender.tasks.Cancel(context.Background(), th.Task); err != nil {
		t.Fatal(err)
	}
	ender.ends.wait()
	release()
	editor.status.wait()
	ender.ends.wait()
	got, _ := r.fake.Message(bothChan, card.TS)
	return got, th.Task
}

// enders are the replicas that can end the task whose status another edits: the same one, and a second.
func enders(t *testing.T, r *slackRig, editor *slackReplica, replicas int) *slackReplica {
	t.Helper()
	if replicas == 1 {
		return editor
	}
	second := r.replica(nil)
	second.linked(t)
	if !r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatal("want two links, one per replica")
	}
	return second
}

// A status edit that read the task before it ended can reach Slack after the edit of the task's end: the thread's last word
// is then the older state. It stays the newest state whichever edit Slack takes last, on one replica and on two.
func TestAStatusEditThatReadTheTaskBeforeItEndedNeverOutlastsTheEnd(t *testing.T) {
	t.Parallel()
	for name, replicas := range map[string]int{"one replica": 1, "two replicas": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := cardRig(t)
			editor := linkedReplica(t, r)
			got, id := endBesideAHeldStatusEdit(t, r, editor, enders(t, r, editor, replicas))
			want := strings.Replace(statusLine("stopped", id), "shop-web", "shop-api", 1)
			t.Logf("an end beside a held status edit: %d chat.postMessage, %d chat.update, the thread reads %q", r.posts(), r.updates(), got.Text)
			if got.Text != want || r.posts() != 1 {
				t.Errorf("text %q, %d posts, want the one message to say %q", got.Text, r.posts(), want)
			}
		})
	}
}
