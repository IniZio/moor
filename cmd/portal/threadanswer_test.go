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
// keeps, the log's rows through RecordTranscript as the machine writes them, and each replies is one replica's reply
// service over the shared database and the fake Slack.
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
	if _, err := g.tasks.RecordMessage(context.Background(), g.task, d); err != nil {
		g.t.Fatal(err)
	}
}

// logged has the agent's log tell rows, as the machine records a runner's transcript line.
func (g *threadRig) logged(kind domain.EventKind, data any) {
	g.t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		g.t.Fatal(err)
	}
	if _, err := g.tasks.RecordTranscript(context.Background(), g.task, []domain.TranscriptRow{{Kind: kind, Data: b}}); err != nil {
		g.t.Fatal(err)
	}
}

func (g *threadRig) next() string {
	g.lines++
	return fmt.Sprintf("log-%d", g.lines)
}

// transcribed is the log's copy of a line that went in: a line typed, an ask's answer, or a line moor typed.
func (g *threadRig) transcribed(text string) {
	g.t.Helper()
	g.logged(domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript, ID: g.next()})
}

func (g *threadRig) agentSaid(text string) {
	g.t.Helper()
	g.logged(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: text, Source: domain.SourceTranscript, ID: g.next()})
}

// replyCall is the log's rows of one call of the reply tool that ended with status.
func (g *threadRig) replyCall(status string) {
	g.t.Helper()
	id := "toolu_" + g.next()
	g.logged(domain.KindTool, domain.ToolData{ID: id, Name: "mcp__moor__reply", Status: domain.ToolInProgress})
	g.logged(domain.KindTool, domain.ToolData{ID: id, Name: "mcp__moor__reply", Status: status})
}

// endTurn writes the note that turn n ended and gives its seq, which the turn's end is handed.
func (g *threadRig) endTurn(n int) int64 {
	g.t.Helper()
	out, err := g.tasks.RecordNote(context.Background(), g.task, domain.NoteText(domain.PhaseTurn, fmt.Sprint(n)))
	if err != nil || len(out.Events) == 0 {
		g.t.Fatalf("the note of turn %d: %v", n, err)
	}
	return out.Events[len(out.Events)-1].Seq
}

// turnEnds ends turn n and runs its end on one replica.
func (g *threadRig) turnEnds(n int) {
	g.t.Helper()
	g.replies().TurnEnded(context.Background(), g.task, g.endTurn(n))
}

func (g *threadRig) reply(text string) string {
	g.t.Helper()
	said, err := g.replies().Reply(context.Background(), g.task, text)
	if err != nil {
		g.t.Fatalf("reply %q: %v", text, err)
	}
	return said
}

// answered has the agent answer the mention that started the task and end its first turn, so what follows is a turn no
// mention began.
func (g *threadRig) answered() {
	g.t.Helper()
	if said := g.reply("Changed the copy."); !strings.HasPrefix(said, "Posted on Slack: ") {
		g.t.Fatalf("the reply to the mention: %q", said)
	}
	g.transcribed(slackLine)
	g.replyCall(domain.ToolCompleted)
	g.turnEnds(1)
}

// say has mia type a line in the portal, through the conversation service of a replica that holds the task's link.
func (g *threadRig) say(text string) {
	g.t.Helper()
	s := conversation.New(conversation.Deps{Tasks: g.replica(nil).db, Act: seat{}, Lines: seat{}, Messages: g.tasks, Echo: g.replies(), Keyboard: &conversation.Keyboard{}})
	if _, _, err := s.SayHere(context.Background(), g.task, miaPerson, text); err != nil {
		g.t.Fatal(err)
	}
}

// seat is a session on this replica that takes every line.
type seat struct{}

func (seat) Steer(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

func (seat) PersonWantsSlot(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

func (seat) Type(context.Context, domain.TaskID, string, string) (string, error) {
	return "", nil
}

func (seat) TypeHeld(context.Context, domain.TaskID, string, string) (string, error) {
	return "", nil
}

func (seat) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (seat) Reopen(context.Context, domain.TaskID, domain.MessageData) (task.Outcome, error) {
	return task.Outcome{}, domain.ErrRefused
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

func (g *threadRig) wantThread(want ...string) {
	g.t.Helper()
	got := g.thread()
	for i, m := range got {
		g.t.Logf("the fake Slack thread, message %d: %q", i+1, m)
	}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		g.t.Errorf("the thread reads %q, want %q", got, want)
	}
}

const (
	miaFirst  = "mia@example.org in moor:\n> first?"
	miaSecond = "mia@example.org in moor:\n> second?"
)

// The reviewer's first case: the reply to an ask's answer beats the log's copy of that answer. The thread gets the reply
// and not the agent's words after it.
func TestAnAsksAnswerWhoseReplyBeatsTheLogCopyGetsOnlyTheReply(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	if said := g.reply("Using the staging key."); !strings.HasPrefix(said, "Posted on Slack, in the thread: ") {
		t.Fatalf("said %q", said)
	}
	g.transcribed("moor answer to ask 1: use the staging key")
	g.replyCall(domain.ToolCompleted)
	g.agentSaid("Replied in the thread.")
	g.turnEnds(2)
	g.wantThread("Changed the copy.", "Using the staging key.")
}

// The reviewer's second case: a line typed while turn 2 runs waits for turn 3. Each line is posted when typed, and each
// turn's answer once, in order.
func TestALineTypedWhileATurnRunsLeavesEachTurnItsAnswer(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.say("first?")
	g.transcribed("first?")
	g.agentSaid("One done.")
	g.say("second?")
	g.turnEnds(2)
	g.transcribed("second?")
	g.agentSaid("Two done.")
	g.turnEnds(3)
	g.wantThread("Changed the copy.", miaFirst, miaSecond, "One done.", "Two done.")
}

// The reviewer's second case: mia types a line while the mention's turn 1 runs, and the log's copy of it lands before
// turn 1's note. The line is posted when typed, the mention's answer once, and turn 2's words once.
func TestALineTypedWhileTurnOneRunsLeavesTurnTwoItsAnswer(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.transcribed(slackLine)
	g.say("status?")
	g.reply("Changed the copy.")
	g.replyCall(domain.ToolCompleted)
	g.agentSaid("Replied to kai.")
	g.transcribed("status?")
	g.turnEnds(1)
	g.agentSaid("All green.")
	g.turnEnds(2)
	g.wantThread("mia@example.org in moor:\n> status?", "Changed the copy.", "All green.")
}

// Each call posts, and the same call made again posts once and says the words are there.
func TestEachReplyCallPostsAndTheSameCallAgainPostsOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.reply("Looking.")
	g.reply("It passes.")
	again := g.reply("It passes.")
	t.Logf("the retry is told %q", again)
	if !strings.HasPrefix(again, "Already in the thread, posted before: https://") {
		t.Errorf("the retry is told %q, want the words already in the thread", again)
	}
	g.wantThread("Changed the copy.", "Looking.", "It passes.")
}

// Two replicas run the end of one turn at once, and again: its last words are posted once.
func TestTwoReplicasAtOneTurnEndPostOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.agentSaid("All green.")
	end := g.endTurn(2)
	replicas := []*conversation.Replies{g.replies(), g.replies()}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 6 {
		wg.Go(func() {
			<-start
			replicas[i%2].TurnEnded(context.Background(), g.task, end)
		})
	}
	close(start)
	wg.Wait()
	replicas[0].TurnEnded(context.Background(), g.task, end)
	g.wantThread("Changed the copy.", "All green.")
	if n := g.fake.Count("chat.postMessage"); n != 2 {
		t.Errorf("%d chat.postMessage calls, want the mention's reply and the one answer", n)
	}
}

// A turn with no reply call posts its last words once, and so does a turn whose reply call failed.
func TestATurnWithNoOrAFailedReplyCallPostsItsLastWords(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.agentSaid("Let me look.")
	g.agentSaid("All green.")
	g.turnEnds(2)
	g.transcribed("and the docs?")
	g.replyCall(domain.ToolFailed)
	g.agentSaid("Docs are green too.")
	g.turnEnds(3)
	g.wantThread("Changed the copy.", "All green.", "Docs are green too.")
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
	g.say("try again?")
	g.transcribed("try again?")
	g.agentSaid("Tried again.")
	_, err = g.replies().Reply(context.Background(), id, "Tried again.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != conversation.NoMention {
		t.Fatalf("err %v, want the refusal %q", err, conversation.NoMention)
	}
	g.turnEnds(1)
	if n := r.fake.Count("chat.postMessage"); n != 0 {
		t.Errorf("%d posts to Slack, want none", n)
	}
}
