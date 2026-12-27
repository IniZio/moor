package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// slackSession is a task's runner as the portal's hands reach it: it holds every task's link here, takes each line, and
// notes it out as the runner does a held line that went in at once.
type slackSession struct {
	db    *store.Store
	tasks *task.Service
	mu    sync.Mutex
	typed []string
}

func (s *slackSession) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (s *slackSession) Type(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	return s.TypeHeld(ctx, id, text, line)
}

func (s *slackSession) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	t, err := s.db.Load(ctx, id)
	if err != nil {
		return "", err //nolint:wrapcheck // a test fake
	}
	s.mu.Lock()
	s.typed = append(s.typed, text)
	s.mu.Unlock()
	out := task.Report{Kind: task.Noted, Run: t.Run, Runner: t.Runner, Text: domain.NoteText(domain.PhaseLineOut, line)}
	_, err = s.tasks.Report(ctx, id, out)
	return "", err //nolint:wrapcheck // a test fake
}

// lines are the texts typed, each without the line that names its writer and where they wrote it.
func (s *slackSession) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.typed))
	for i, text := range s.typed {
		_, out[i], _ = strings.Cut(text, "answer with the reply tool:\n\n")
	}
	return out
}

// wakeRig is a Slack rig whose replica hands each line it routes to a session through the portal's conversation, and a
// task Kai started in #shop that runs on r1.
type wakeRig struct {
	*slackRig
	p       *slackReplica
	session *slackSession
	root    slacktest.Sent
	id      domain.TaskID
	// turns is the newest turn end reported, which the agent's working line carries as the runner's does.
	turns int64
}

func newWakeRig(t *testing.T) *wakeRig {
	t.Helper()
	return newWakeRigOn(t, newSlackRig(t))
}

// newWakeRigOn is a wake rig on the Slack rig r.
func newWakeRigOn(t *testing.T, r *slackRig) *wakeRig {
	t.Helper()
	db, err := store.Open(context.Background(), r.dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	session := &slackSession{db: db, tasks: task.New(db, r.clock, r.config())}
	r.hands = conversation.New(conversation.Deps{Tasks: db, Newer: db, Now: r.clock.Now, Lines: session})
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	w := &wakeRig{slackRig: r, p: p, session: session}
	w.root = r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	th, _ := p.thread(t, shopChan+"/"+w.root.TS)
	w.id = th.Task
	w.report(task.Report{Kind: task.SlotTaken, Runner: "r1"})
	w.report(task.Report{Kind: task.PartsUp, Run: 1, Runner: "r1"})
	return w
}

func (w *wakeRig) report(rep task.Report) {
	w.t.Helper()
	if _, err := w.p.tasks.Report(context.Background(), w.id, rep); err != nil {
		w.t.Fatal(err)
	}
}

// done publishes the task's page and ends its turn, and a person ends the idle task: done, its containers kept for the
// keep window.
func (w *wakeRig) done() {
	w.t.Helper()
	w.publish()
	w.turnEnds(1)
	if _, err := w.p.tasks.End(context.Background(), w.id); err != nil {
		w.t.Fatal(err)
	}
	if got := w.state(); got != domain.Done {
		w.t.Fatalf("published task is %s, want done", got)
	}
}

// publish publishes the task's page.
func (w *wakeRig) publish() {
	w.t.Helper()
	if _, err := w.p.tasks.Publish(context.Background(), w.id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"}); err != nil {
		w.t.Fatal(err)
	}
}

// turnEnds is the agent's turn number turn ending cleanly, as its runner reports it.
func (w *wakeRig) turnEnds(turn int64) {
	w.t.Helper()
	w.turns = max(w.turns, turn)
	w.report(task.Report{Kind: task.TurnEnded, Turn: turn, Run: 1, Runner: "r1"})
}

// say writes each text as Mei in the task's thread, the given time apart, and runs one pass over them.
func (w *wakeRig) say(apart time.Duration, texts ...string) []slacktest.Sent {
	w.t.Helper()
	acks := len(w.fake.Acks())
	var sent []slacktest.Sent
	for i, text := range texts {
		if i > 0 {
			time.Sleep(apart)
		}
		sent = append(sent, w.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: text, ThreadTS: w.root.TS}))
	}
	w.waitAcks(acks + len(texts))
	w.p.pass()
	return sent
}

// turnStarts is the agent starting a turn on what was typed, as its runner reports it.
func (w *wakeRig) turnStarts() {
	w.t.Helper()
	w.report(task.Report{Kind: task.Working, Run: 1, Runner: "r1", Turn: w.turns})
}

func (w *wakeRig) state() domain.State {
	w.t.Helper()
	got, err := w.p.db.Load(context.Background(), w.id)
	if err != nil {
		w.t.Fatal(err)
	}
	return got.State
}

// moves are the reasons of the task's state rows after the first seq rows.
func (w *wakeRig) moves(after int64) []string {
	w.t.Helper()
	rows, err := w.p.db.EventsAfter(context.Background(), w.id, after, 500)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var d domain.StateData
		if r.Kind == domain.KindState && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, d.From+" to "+d.To+": "+d.Reason)
		}
	}
	return out
}

func (w *wakeRig) lastSeq() int64 {
	w.t.Helper()
	got, err := w.p.db.Load(context.Background(), w.id)
	if err != nil {
		w.t.Fatal(err)
	}
	return got.LastSeq
}

// A Slack line to a done task that keeps its containers goes into its session, as a line typed in the portal does: the
// agent's turn on it runs the task again, and the agent's reply goes to the Slack thread once.
func TestASlackLineToADoneTaskThatKeepsItsContainersIsTypedAndRunsItAgain(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	w.done()
	seq := w.lastSeq()
	line := w.say(0, "also the footer")[0]
	if out := w.p.outcome(t, line.EventID); out != "passed to task "+string(w.id) {
		t.Errorf("outcome %q", out)
	}
	if got := w.session.lines(); !slices.Equal(got, []string{"also the footer"}) {
		t.Fatalf("typed %q, want the Slack line in the kept session", got)
	}
	w.turnStarts()
	if got, want := w.moves(seq), []string{"done to running: someone else typed"}; !slices.Equal(got, want) {
		t.Errorf("moves %q, want %q", got, want)
	}
	w.repliesOnceInThread()
}

// repliesOnceInThread has the agent reply twice with the reply tool: one reply posts, in the task's thread.
func (w *wakeRig) repliesOnceInThread() {
	w.t.Helper()
	replies := conversation.NewReplies(conversation.ReplyDeps{Tasks: w.p.db, Rows: w.p.db, Messages: w.p.tasks, Failures: w.p.tasks, Replier: replier{surfaces{slack: w.slackReplier(nil)}}})
	before := w.botPosts()
	for range 2 {
		if _, err := replies.Reply(context.Background(), w.id, "Changed the footer."); err != nil {
			w.t.Fatal(err)
		}
	}
	if n := w.botPosts() - before; n != 1 {
		w.t.Errorf("%d replies posted, want one", n)
	}
	for _, m := range w.fake.Messages() {
		if m.BotID != "" && m.ThreadTS != w.root.TS {
			w.t.Errorf("the reply went to thread %q, want %q", m.ThreadTS, w.root.TS)
		}
	}
}

// Two Slack lines a moment apart to a done task that keeps its containers both go in, and the task runs again once.
func TestTwoSlackLinesToAKeptDoneTaskAreBothTypedAndReopenItOnce(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	w.done()
	seq := w.lastSeq()
	w.say(100*time.Millisecond, "also the footer", "and the header")
	if got, want := w.session.lines(), []string{"also the footer", "and the header"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", got, want)
	}
	w.turnStarts()
	w.turnStarts()
	if got, want := w.moves(seq), []string{"done to running: someone else typed"}; !slices.Equal(got, want) {
		t.Errorf("moves %q, want %q", got, want)
	}
}

// A Slack line to a running task goes into its session and moves nothing.
func TestASlackLineToARunningTaskIsTypedAndMovesNothing(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	seq := w.lastSeq()
	w.say(0, "also the footer")
	if got := w.session.lines(); !slices.Equal(got, []string{"also the footer"}) {
		t.Errorf("typed %q", got)
	}
	if got := w.moves(seq); len(got) != 0 || w.state() != domain.Running {
		t.Errorf("moves %q, state %s, want none and running", got, w.state())
	}
}

// A Slack line to a done task whose containers are gone starts it again with the line held for that start, and types
// nothing into the session that is gone.
func TestASlackLineToADoneTaskWhoseContainersAreGoneQueuesItAndTypesNothing(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	w.done()
	w.clock.Advance(slackCfg.KeepWindow)
	if _, err := w.p.tasks.Released(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	line := w.say(0, "also the footer")[0]
	if out := w.p.outcome(t, line.EventID); out != "passed to task "+string(w.id)+", which starts again" {
		t.Errorf("outcome %q", out)
	}
	if got := w.session.lines(); len(got) != 0 || w.state() != domain.Queued {
		t.Errorf("typed %q, state %s, want nothing typed and the task queued", got, w.state())
	}
}
