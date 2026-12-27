package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// githubComments is GitHub as a recorder of the comments moor posts.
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

func (g *threadRig) repliesWith(github surface) *conversation.Replies {
	rep := g.replica(nil)
	return conversation.NewReplies(conversation.ReplyDeps{
		Tasks: rep.db, Rows: rep.db, Messages: rep.tasks, Failures: rep.tasks, Threads: rep.db, PublicURL: slackPublic,
		Replier: replier{surfaces{slack: g.slackReplier(nil), github: github}},
	})
}

// A task a Slack mention started gets a GitHub mention, and the agent ends its turn with no reply call: nothing it said
// reaches the pull request, which may be public, and nothing reaches the thread.
func TestAGitHubMentionInASlackBornTaskPostsNoLastWords(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	gh := &githubComments{}
	if said, err := g.repliesWith(gh).Reply(context.Background(), g.task, "Changed the copy."); err != nil {
		t.Fatalf("the reply to the mention: %q %v", said, err)
	}
	g.endTurn(1)
	g.record(domain.MessageData{
		Role: domain.RolePerson, Text: "add a test", Source: domain.SourceTyped, ID: "github-comment-7", Held: domain.HeldScreen,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: "7", URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-7"},
	})
	if _, err := g.tasks.RecordNote(context.Background(), g.task, domain.NoteText(domain.PhaseLineOut, "github-comment-7")); err != nil {
		t.Fatal(err)
	}
	g.agentSaid("proxy refused host internal.corp; secret NAME DB_PASSWORD missing")
	g.endTurn(2)
	g.repliesWith(gh).TurnEnded(context.Background(), g.task)
	for i, c := range gh.got {
		t.Logf("GitHub comment %d under %s: %q", i+1, c.Key, c.Full())
	}
	if len(gh.got) != 0 {
		t.Errorf("%d comments on GitHub, want none: the turn published no output", len(gh.got))
	}
	g.wantThread("Changed the copy.")
}

// The reply of turn 2 lands before the note that turn 1 ended: each turn's answer is posted once, with its own quote.
func TestAReplyBeforeTheTurnNoteBeforeItAnswersItsOwnTurn(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	ctx := context.Background()
	g.answered()
	g.typed(miaPerson, "first?")
	g.transcribed("first?")
	g.agentSaid("One done.")
	g.typed(miaPerson, "second?")
	if said, err := g.replies().Reply(ctx, g.task, "Two done."); err != nil {
		t.Fatalf("the reply of turn 2: %q %v", said, err)
	}
	g.endTurn(2)
	g.replies().TurnEnded(ctx, g.task)
	g.transcribed("second?")
	g.agentSaid("Two done.")
	g.endTurn(3)
	g.replies().TurnEnded(ctx, g.task)
	g.replies().TurnEnded(ctx, g.task)
	g.wantThread("Changed the copy.",
		"> second?  — mia@example.org, typed in moor\n\nTwo done.",
		"> first?  — mia@example.org, typed in moor\n\nOne done.")
}

// A reply early in a turn, then more rows than the replies read back, then the turn's end: one post.
func TestALongTurnAfterAnEarlyReplyPostsOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	ctx := context.Background()
	g.answered()
	g.typed(miaPerson, "try again?")
	g.transcribed("try again?")
	if said, err := g.replies().Reply(ctx, g.task, "Tried again."); err != nil {
		t.Fatalf("the early reply: %q %v", said, err)
	}
	for i := range 2100 {
		g.agentSaid("step " + strings.Repeat("x", i%7))
	}
	g.endTurn(2)
	g.replies().TurnEnded(ctx, g.task)
	g.wantThread("Changed the copy.", miaQuote+"\n\nTried again.")
}

const pingText = "<!channel> & <!here> <@U1> <https://evil.example|x>\n> leading"

const pingEscaped = "&lt;!channel&gt; &amp; &lt;!here&gt; &lt;@U1&gt; &lt;https://evil.example|x&gt;"

// A line typed in the portal is quoted as words: it pings no channel and no person.
func TestAPortalLineQuotedPingsNobody(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.typed(miaPerson, pingText)
	if said, err := g.replies().Reply(context.Background(), g.task, "Done."); err != nil {
		t.Fatalf("said %q, err %v", said, err)
	}
	g.wantThread("Changed the copy.", "> "+pingEscaped+"\n> &gt; leading  — mia@example.org, typed in moor\n\nDone.")
}

// The agent's last words are posted as words too.
func TestLastWordsPingNobody(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.agentSaid(pingText)
	g.endTurn(2)
	g.replies().TurnEnded(context.Background(), g.task)
	g.wantThread("Changed the copy.", pingEscaped+"\n&gt; leading")
}
