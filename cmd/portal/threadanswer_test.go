package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const miaPerson = domain.Person("mia@example.org")

// threadRig is a task a Slack mention started, with its thread in the fake workspace: each helper adds the rows the portal
// keeps, and each replies is one replica's reply service over the shared database and the fake Slack.
type threadRig struct {
	*slackRig
	t     *testing.T
	task  domain.TaskID
	root  slacktest.Sent
	tasks *task.Service
	lines int
}

func newThreadRig(t *testing.T) *threadRig {
	t.Helper()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	th, found := p.thread(t, shopChan+"/"+sent.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want a task started on it", th, found)
	}
	return &threadRig{slackRig: r, t: t, task: th.Task, root: sent, tasks: p.tasks}
}

func (g *threadRig) replies() *conversation.Replies {
	rep := g.replica(nil)
	return conversation.NewReplies(conversation.ReplyDeps{
		Tasks: rep.db, Rows: rep.db, Messages: rep.tasks, Failures: rep.tasks, Threads: rep.db, PublicURL: slackPublic,
		Replier: replier{surfaces{slack: g.slackReplier(nil)}},
	})
}

func (g *threadRig) record(d domain.MessageData) {
	g.t.Helper()
	g.lines++
	if d.Source == domain.SourceTranscript {
		d.ID = fmt.Sprintf("line-%d", g.lines)
	}
	if _, err := g.tasks.RecordMessage(context.Background(), g.task, d); err != nil {
		g.t.Fatal(err)
	}
}

// typed is a line a person typed in the portal.
func (g *threadRig) typed(by domain.Person, text string) {
	g.t.Helper()
	g.record(domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped})
}

// transcribed is a line the agent's log read back with no typed row behind it: an ask's answer, or a line moor typed.
func (g *threadRig) transcribed(text string) {
	g.t.Helper()
	g.record(domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript})
}

func (g *threadRig) agentSaid(text string) {
	g.t.Helper()
	g.record(domain.MessageData{Role: domain.RoleAgent, Text: text, Source: domain.SourceTranscript})
}

func (g *threadRig) endTurn(n int) {
	g.t.Helper()
	if _, err := g.tasks.RecordNote(context.Background(), g.task, domain.NoteText(domain.PhaseTurn, fmt.Sprint(n))); err != nil {
		g.t.Fatal(err)
	}
}

// answered has the agent answer the mention that started the task and end its first turn, so what follows is a turn no
// mention began.
func (g *threadRig) answered() {
	g.t.Helper()
	if said, err := g.replies().Reply(context.Background(), g.task, "Changed the copy."); err != nil || !strings.HasPrefix(said, "Posted on Slack: ") {
		g.t.Fatalf("the reply to the mention: %q %v", said, err)
	}
	g.endTurn(1)
}

// thread is what the bot posted in the task's thread, in order.
func (g *threadRig) thread() []string {
	var out []string
	for _, m := range g.fake.Messages() {
		if m.BotID != "" {
			if m.ThreadTS != g.root.TS {
				g.t.Errorf("a post of the bot went to %q, want the thread %q", m.ThreadTS, g.root.TS)
			}
			out = append(out, m.MarkdownText)
		}
	}
	return out
}

// replyRows counts the agent's replies the task keeps as rows.
func (g *threadRig) replyRows() int {
	g.t.Helper()
	rows, err := g.replica(nil).db.EventsAfter(context.Background(), g.task, 0, 1000)
	if err != nil {
		g.t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil && d.Role == domain.RoleAgent && d.Source == domain.SourceReply {
			n++
		}
	}
	return n
}

func (g *threadRig) wantThread(want ...string) {
	g.t.Helper()
	if got := g.thread(); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		g.t.Errorf("the thread reads %q, want %q", got, want)
	}
}

const miaQuote = "> try again?  — mia@example.org, typed in moor"

func TestALineTypedInThePortalIsAnsweredInTheThreadWithTheLineQuoted(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.typed(miaPerson, "try again?")
	said, err := g.replies().Reply(context.Background(), g.task, "Tried again. It passes.")
	if err != nil || !strings.HasPrefix(said, "Posted on Slack, in the thread: https://") {
		t.Fatalf("said %q, err %v, want where it posted", said, err)
	}
	g.wantThread("Changed the copy.", miaQuote+"\n\nTried again. It passes.")
}

func TestAnAskAnswerTurnIsAnsweredInTheThread(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("Answer to your question: use the staging key.")
	if said, err := g.replies().Reply(context.Background(), g.task, "Using the staging key."); err != nil || !strings.HasPrefix(said, "Posted on Slack, in the thread: ") {
		t.Fatalf("said %q, err %v", said, err)
	}
	g.wantThread("Changed the copy.", "Using the staging key.")
}

func TestATurnWithNoReplyCallPostsItsLastMessageOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("resume")
	g.agentSaid("Let me look.")
	g.agentSaid("Checked it. All green.")
	g.endTurn(2)
	for range 2 {
		g.replies().TurnEnded(context.Background(), g.task)
	}
	g.wantThread("Changed the copy.", "Checked it. All green.")
}

// A turn begun by a mention that ends with no reply call is answered under that mention.
func TestAMentionTurnWithNoReplyCallPostsItsLastMessage(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.agentSaid("Changed the copy.")
	g.endTurn(1)
	g.replies().TurnEnded(context.Background(), g.task)
	g.wantThread("Changed the copy.")
}

func TestATurnThatRepliedGetsNothingFromItsEnd(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.typed(miaPerson, "try again?")
	if _, err := g.replies().Reply(context.Background(), g.task, "Tried again."); err != nil {
		t.Fatal(err)
	}
	g.agentSaid("Tried again. Done.")
	g.endTurn(2)
	g.replies().TurnEnded(context.Background(), g.task)
	g.wantThread("Changed the copy.", miaQuote+"\n\nTried again.")
	if n := g.replyRows(); n != 2 {
		t.Errorf("%d reply rows on the task, want the mention's and the one answer", n)
	}
}

func TestTwoReplicasAndARepeatedTurnEndPostOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.typed(miaPerson, "try again?")
	g.agentSaid("Tried again. It passes.")
	g.endTurn(2)
	replicas := []*conversation.Replies{g.replies(), g.replies()}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 6 {
		wg.Go(func() {
			<-start
			replicas[i%2].TurnEnded(context.Background(), g.task)
		})
	}
	close(start)
	wg.Wait()
	replicas[0].TurnEnded(context.Background(), g.task)
	g.wantThread("Changed the copy.", miaQuote+"\n\nTried again. It passes.")
	if n := g.fake.Count("chat.postMessage"); n != 2 {
		t.Errorf("%d chat.postMessage calls, want the mention's reply and the one answer", n)
	}
}

func TestASecondReplyCallInATurnIsRefusedAndPostsNothing(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.typed(miaPerson, "try again?")
	if _, err := g.replies().Reply(context.Background(), g.task, "Tried again."); err != nil {
		t.Fatal(err)
	}
	_, err := g.replies().Reply(context.Background(), g.task, "And one more thing.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || !strings.Contains(string(refused), "this turn's answer is already in the thread; a turn posts once") {
		t.Fatalf("err %v, want the refusal that says a turn posts once", err)
	}
	g.wantThread("Changed the copy.", miaQuote+"\n\nTried again.")
}

func TestAMentionsSecondReplyCallInATurnIsRefusedInTheSameWords(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	if _, err := g.replies().Reply(context.Background(), g.task, "Changed the copy."); err != nil {
		t.Fatal(err)
	}
	_, err := g.replies().Reply(context.Background(), g.task, "Again.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || !strings.Contains(string(refused), "a turn posts once") {
		t.Fatalf("err %v, want the refusal that says a turn posts once", err)
	}
	g.wantThread("Changed the copy.")
}

// A task with no thread is answered as it was: a line typed in the portal has no mention to answer, and no turn's end
// posts anything to Slack.
func TestATaskWithNoThreadPostsNothingToSlack(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := r.replica(nil)
	id, err := rep.db.NextTaskID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rep.tasks.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: slackWeb, Prompt: "fix it", By: kaiPerson, RepoDefault: true}); err != nil {
		t.Fatal(err)
	}
	g := &threadRig{slackRig: r, t: t, task: id, tasks: rep.tasks}
	g.typed(miaPerson, "try again?")
	g.agentSaid("Tried again.")
	_, err = g.replies().Reply(context.Background(), id, "Tried again.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != conversation.NoMention {
		t.Fatalf("err %v, want the refusal %q", err, conversation.NoMention)
	}
	g.endTurn(1)
	g.replies().TurnEnded(context.Background(), id)
	if n := r.fake.Count("chat.postMessage"); n != 0 {
		t.Errorf("%d posts to Slack, want none", n)
	}
}

// The live sequence of a thread, as the fake Slack holds it: a mention, a line typed in the portal, an ask's answer, and a
// turn that ends without a reply call.
func TestTheLiveSequenceOfAThreadReachesTheThread(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	ctx := context.Background()
	if _, err := g.replies().Reply(ctx, g.task, "Changed the copy."); err != nil {
		t.Fatal(err)
	}
	g.endTurn(1)
	g.typed(miaPerson, "try again?")
	if _, err := g.replies().Reply(ctx, g.task, "Tried again. It passes."); err != nil {
		t.Fatal(err)
	}
	g.endTurn(2)
	g.transcribed("Answer to your question: use the staging key.")
	if _, err := g.replies().Reply(ctx, g.task, "Using the staging key."); err != nil {
		t.Fatal(err)
	}
	g.endTurn(3)
	g.typed(miaPerson, "status?")
	g.agentSaid("All green. Nothing else to do.")
	g.endTurn(4)
	g.replies().TurnEnded(ctx, g.task)
	g.replies().TurnEnded(ctx, g.task)
	want := []string{
		"Changed the copy.",
		miaQuote + "\n\nTried again. It passes.",
		"Using the staging key.",
		"> status?  — mia@example.org, typed in moor\n\nAll green. Nothing else to do.",
	}
	g.wantThread(want...)
	for i, m := range g.thread() {
		t.Logf("thread message %d:\n%s", i+1, m)
	}
}
