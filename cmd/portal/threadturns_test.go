package main

import (
	"context"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// githubComments is GitHub as a recorder of the comments moor posts, each as the sender prints it.
type githubComments struct {
	mu  sync.Mutex
	got []domain.Reply
}

func (g *githubComments) Reply(_ context.Context, r domain.Reply) (domain.Posted, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.got = append(g.got, r)
	return domain.Posted{At: "https://github.com/example-org/shop-web/pull/90#issuecomment-7"}, nil
}

func (g *githubComments) Acknowledge(context.Context, domain.Origin) error { return nil }

func (g *githubComments) printed(t *testing.T) []string {
	t.Helper()
	var out []string
	for i, c := range g.got {
		t.Logf("the fake GitHub, comment %d under %s: %q", i+1, c.Key, c.Asked())
		out = append(out, c.Asked())
	}
	return out
}

func (g *threadRig) repliesWith(github surface) *conversation.Replies {
	rep := g.replica(nil)
	return conversation.NewReplies(conversation.ReplyDeps{
		Tasks: rep.db, Rows: rep.db, Messages: rep.tasks, Failures: rep.tasks, Threads: rep.db, PublicURL: slackPublic,
		Replier: replier{surfaces{slack: g.slackReplier(nil), github: github}},
	})
}

const leak = "proxy refused host internal.corp; secret NAME DB_PASSWORD missing"

// githubMention has kai's comment 7 on the pull request typed to the agent.
func (g *threadRig) githubMention() {
	g.t.Helper()
	g.record(domain.MessageData{
		Role: domain.RolePerson, Text: "add a test", Source: domain.SourceTyped, ID: "github-comment-7", Held: domain.HeldScreen,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: "7", URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-7"},
	})
	if _, err := g.tasks.RecordNote(context.Background(), g.task, domain.NoteText(domain.PhaseLineOut, "github-comment-7")); err != nil {
		g.t.Fatal(err)
	}
	g.transcribed("kai on GitHub wrote; answer with the reply tool:\n\nadd a test")
}

// A GitHub mention in a task a Slack mention started, ended with no reply call: the pull request, which may be public,
// gets nothing of the agent's words, and the thread gets its last words.
func TestAGitHubMentionWithNoReplyLeavesItsLastWordsInTheThreadOnly(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	gh := &githubComments{}
	g.answered()
	g.githubMention()
	g.agentSaid(leak)
	g.repliesWith(gh).TurnEnded(context.Background(), g.task, g.endTurn(2))
	if got := gh.printed(t); len(got) != 0 {
		t.Errorf("GitHub got %q, want nothing: the turn published no output", got)
	}
	g.wantThread("Changed the copy.", leak)
}

// The reply tool in that turn answers on GitHub, and the turn's end sees the call and posts nothing in the thread.
func TestAGitHubMentionAnsweredOnGitHubLeavesTheThreadAlone(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	gh := &githubComments{}
	g.answered()
	g.githubMention()
	if said, err := g.repliesWith(gh).Reply(context.Background(), g.task, "Added the test."); err != nil {
		t.Fatalf("said %q, err %v", said, err)
	}
	g.replyCall(domain.ToolCompleted)
	g.agentSaid(leak)
	g.repliesWith(gh).TurnEnded(context.Background(), g.task, g.endTurn(2))
	if got := gh.printed(t); len(got) != 1 || got[0] != "Added the test." {
		t.Errorf("GitHub got %q, want only the reply", got)
	}
	g.wantThread("Changed the copy.")
}

// The first line of turn 3 and its reply are told before the note of turn 2, as a line typed between turns can be. Turn
// 2 still posts its last words: no answer is lost, and turn 3 may post its words beside its reply.
func TestARowOfTheNextTurnBeforeTheNoteLosesNoAnswer(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("first?")
	g.agentSaid("One done.")
	g.transcribed("second?")
	g.reply("Two done.")
	g.replyCall(domain.ToolCompleted)
	g.turnEnds(2)
	g.agentSaid("Two done, posted.")
	g.turnEnds(3)
	g.wantThread("Changed the copy.", "Two done.", "One done.", "Two done, posted.")
}

// A harness whose log no reader reads, as grok's and the stand-in's, tells no rows: its turn's end posts nothing.
func TestATurnOfAHarnessWithNoLogReaderPostsNothing(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.reply("Changed the copy.")
	g.turnEnds(1)
	g.record(domain.MessageData{Role: domain.RolePerson, By: miaPerson, Text: "status?", Source: domain.SourceTyped})
	g.turnEnds(2)
	g.wantThread("Changed the copy.")
}
