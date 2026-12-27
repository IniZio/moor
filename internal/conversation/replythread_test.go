package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// threadWorld is a replyWorld whose task was started on a thread, written first on surface.
type threadWorld struct {
	*replyWorld
	surface string
	lonely  bool
	calls   int
}

func (w *threadWorld) ThreadOfTask(context.Context, domain.TaskID) (domain.ThreadKey, string, bool, error) {
	return domain.ThreadKey{Surface: "t", Ref: "r"}, "", !w.lonely, nil
}

func (w *threadWorld) Thread(context.Context, domain.ThreadKey) (domain.Thread, bool, error) {
	return domain.Thread{Line: &domain.MessageData{Origin: &domain.Origin{Surface: w.surface, Account: "kai", Ref: "C1/1.0/1.0", URL: "https://x.slack.com/archives/C1/p10"}}}, true, nil
}

func (w *threadWorld) replica() *conversation.Replies {
	return conversation.NewReplies(conversation.ReplyDeps{Tasks: w, Rows: w, Messages: w, Failures: w, Replier: w, Threads: w, PublicURL: "https://moor.example"})
}

func (w *threadWorld) typed(text string) {
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: text, Source: domain.SourceTyped})
}

// heard is the agent's log's copy of a line that went in.
func (w *threadWorld) heard(text string) {
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript, ID: "p-" + text})
}

func (w *threadWorld) said(text string) {
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: text, Source: domain.SourceTranscript, ID: "a-" + text})
}

// replyCall is the log's rows of one call of the reply tool, which ended with status.
func (w *threadWorld) replyCall(status string) {
	w.calls++
	id := "toolu_" + string(rune('a'+w.calls))
	w.add(domain.KindTool, domain.ToolData{ID: id, Name: "mcp__moor__reply", Status: domain.ToolInProgress})
	w.add(domain.KindTool, domain.ToolData{ID: id, Name: "mcp__moor__reply", Status: status})
}

func (w *threadWorld) endTurn(n string) int64 {
	w.turn(n)
	return w.lastTurn()
}

func newThreadWorld(t *testing.T, surface string) *threadWorld {
	t.Helper()
	return &threadWorld{replyWorld: newReplyWorld(t), surface: surface}
}

func (w *threadWorld) logPosts() {
	for _, p := range w.posts {
		w.t.Logf("posted on %s under %s: %q", p.To.Surface, p.Key, p.Full())
	}
}

// A reply with no mention to answer goes to the thread's root with the outputs published since the turn before, and the
// turn's end, which the log tells of the completed call, posts nothing more.
func TestAReplyWithNoMentionIsPostedAtTheRootAndItsTurnsEndPostsNothing(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.turn("1")
	w.typed("try again?")
	w.published("Report", 2, "https://results.example/7/report")
	said, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	if err != nil || !strings.HasPrefix(said, "Posted on Slack, in the thread: ") {
		t.Fatalf("said %q, err %v", said, err)
	}
	w.heard("try again?")
	w.replyCall(domain.ToolCompleted)
	w.said("Replied in the thread.")
	end := w.endTurn("2")
	w.replica().TurnEnded(context.Background(), "t1", end)
	w.logPosts()
	if len(w.posts) != 1 {
		t.Fatalf("%d posts, want the one reply", len(w.posts))
	}
	got := w.posts[0]
	if !strings.HasPrefix(got.Key, "reply-t1-1-") || got.To.Ref != "C1/1.0/1.0" || got.Full() != "It passes.\n\n[Report v2](https://results.example/7/report)" {
		t.Errorf("post %+v, want the root, the words and the links", got)
	}
}

// Each call posts: two calls with other words in one turn are two posts.
func TestTwoReplyCallsInATurnWithOtherWordsPostTwice(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("try again?")
	for _, text := range []string{"Looking.", "It passes."} {
		if said, err := w.replica().Reply(context.Background(), "t1", text); err != nil || !strings.HasPrefix(said, "Posted on Slack, in the thread: ") {
			t.Fatalf("%q: said %q, err %v", text, said, err)
		}
	}
	w.logPosts()
	if len(w.posts) != 2 || w.posts[0].Text != "Looking." || w.posts[1].Text != "It passes." {
		t.Errorf("posts %+v, want both", w.posts)
	}
}

// The same call made again, by a retry or another replica, posts once, keeps one row, and says the words are there.
func TestTheSameReplyCallMadeAgainPostsOnceAndSaysSo(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("try again?")
	if _, err := w.replica().Reply(context.Background(), "t1", "It passes."); err != nil {
		t.Fatal(err)
	}
	rows := len(w.rows)
	said, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	t.Logf("the retry is told %q", said)
	if err != nil || !strings.HasPrefix(said, "Already in the thread, posted before: https://") {
		t.Errorf("said %q, err %v, want the words already in the thread", said, err)
	}
	if len(w.posts) != 1 || len(w.rows) != rows {
		t.Errorf("%d posts, %d new rows, want one post and no row", len(w.posts), len(w.rows)-rows)
	}
}

// A turn with no reply call posts its last words once at the root, under the claim of their own message.
func TestATurnWithNoReplyCallPostsItsLastWordsOnce(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.heard("status?")
	w.said("Let me look.")
	w.said("All green.")
	end := w.endTurn("1")
	for range 2 {
		w.replica().TurnEnded(context.Background(), "t1", end)
	}
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].Full() != "All green." || w.posts[0].Key != "reply-end-t1-a-All green." {
		t.Errorf("posts %+v, want the last words once under their message's claim", w.posts)
	}
}

// A reply call that failed answers nothing: its turn posts its last words.
func TestATurnWhoseReplyCallFailedPostsItsLastWords(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.heard("status?")
	w.replyCall(domain.ToolFailed)
	w.said("All green.")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].Full() != "All green." {
		t.Errorf("posts %+v, want the last words", w.posts)
	}
}

// The review turn of a saved task's first version posts nothing at its end, and a turn that ended on a question posts it.
func TestAReviewTurnPostsNothingAndAQuestionIsPosted(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.said("Which staging key?")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	w.add(domain.KindNote, domain.NoteData{Text: domain.PhaseReview})
	w.heard("Review your first version.")
	w.said("Reviewed. It holds.")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("2"))
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].Full() != "Which staging key?" {
		t.Errorf("posts %+v, want only the question", w.posts)
	}
}

// A harness whose log no reader reads, as grok's and the stand-in's, tells no rows: its turn's end posts nothing.
func TestATurnWithNoLogPostsNothing(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("anything?")
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "It passes.", Source: domain.SourceReply, ID: "reply-x"})
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	if len(w.posts) != 0 {
		t.Errorf("posts %+v, want none", w.posts)
	}
}

// A failed post of a reply leaves one row a person reads and is told why.
func TestAFailedThreadReplyLeavesARowAndSaysWhy(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("try again?")
	w.fail = errors.New("Slack answered HTTP 502")
	_, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || !strings.HasPrefix(string(refused), "Not posted: Slack answered HTTP 502.") {
		t.Fatalf("err %v, want a refusal that says why", err)
	}
	if got := w.errors(); len(got) != 1 || !strings.HasSuffix(got[0], ": The reply to the thread on Slack was not posted: Slack answered HTTP 502") {
		t.Errorf("rows %q, want one that says what was not posted and why", got)
	}
}

// A thread on GitHub has no root: a pull request may be public, so a line typed in the portal is no mention to answer and
// the turn's last words never leave moor, as before.
func TestAGitHubThreadKeepsEveryRuleItHad(t *testing.T) {
	w := newThreadWorld(t, "GitHub")
	w.turn("1")
	w.typed("try again?")
	w.said("It passes.")
	_, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != conversation.NoMention {
		t.Fatalf("err %v, want the refusal %q", err, conversation.NoMention)
	}
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("2"))
	if len(w.posts) != 0 {
		t.Errorf("posts %+v, want none", w.posts)
	}
}

func TestATaskWhoseThreadsRowIsMissingKeepsEveryRuleItHad(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.lonely = true
	w.typed("try again?")
	w.said("It passes.")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	if _, err := w.replica().Reply(context.Background(), "t1", "x"); err == nil || len(w.posts) != 0 {
		t.Errorf("err %v, posts %+v, want the refusal and no post", err, w.posts)
	}
}

const leak = "proxy refused host internal.corp; secret NAME DB_PASSWORD missing"

// A GitHub mention in a task a Slack thread started, ended with no reply call: the pull request, which may be public,
// gets only the links, and the agent's last words go to the Slack thread.
func TestAGitHubMentionWithNoReplyGetsTheLinksAndTheThreadTheLastWords(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.mention("7")
	w.heard("add a test")
	w.said(leak)
	w.published("Report", 2, "https://results.example/7/report")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	w.logPosts()
	if len(w.posts) != 2 || w.posts[0].To.Surface != "GitHub" || w.posts[0].Full() != "[Report v2](https://results.example/7/report)" ||
		w.posts[1].To.Surface != domain.SurfaceSlack || w.posts[1].Full() != leak {
		t.Errorf("posts %+v, want the links on GitHub and the last words in the thread", w.posts)
	}
}

// The reply tool in that turn answers on GitHub, and the turn's end sees the call and posts nothing in the thread.
func TestAGitHubMentionAnsweredOnGitHubPostsNothingInTheThread(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.mention("7")
	said, err := w.replica().Reply(context.Background(), "t1", "Added the test.")
	if err != nil || len(w.posts) != 1 || w.posts[0].To.Surface != "GitHub" || w.posts[0].Key != "reply-github-comment-7" {
		t.Fatalf("said %q, err %v, posts %+v, want the answer on GitHub under the mention", said, err, w.posts)
	}
	w.heard("add a test")
	w.replyCall(domain.ToolCompleted)
	w.said(leak)
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	w.logPosts()
	if len(w.posts) != 1 {
		t.Errorf("posts %+v, want only the answer on GitHub", w.posts)
	}
}

// A line typed in moor is posted in the thread once, as its own message; a task with no thread gets nothing.
func TestATypedLineIsPostedInTheThreadOnce(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	for range 2 {
		w.replica().Typed(context.Background(), "t1", "mia@example.org", "try again?\nand the docs", "line-A")
	}
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].Key != "reply-line-A" || w.posts[0].Full() != "mia@example.org in moor:\n> try again?\n> and the docs" || len(w.rows) != 0 {
		t.Errorf("posts %+v, rows %d, want the line once, quoted, and no row", w.posts, len(w.rows))
	}
	lone := newThreadWorld(t, domain.SurfaceSlack)
	lone.lonely = true
	lone.replica().Typed(context.Background(), "t1", "mia@example.org", "try again?", "line-B")
	if len(lone.posts) != 0 {
		t.Errorf("posts %+v, want none for a task with no thread", lone.posts)
	}
}

// A turn's end that never ran, as on a replica that died, is caught up by the next note: its answer is posted, then the
// next turn's, which carries the links to the outputs published since the note before it.
func TestTheNextNotePostsTheAnswerOfATurnWhoseEndNeverRan(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.heard("one?")
	w.said("One done.")
	w.turn("1")
	w.heard("two?")
	w.said("Two done.")
	w.published("Report", 2, "https://results.example/7/report")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("2"))
	w.logPosts()
	if len(w.posts) != 2 || w.posts[0].Full() != "One done." || w.posts[1].Full() != "Two done.\n\n[Report v2](https://results.example/7/report)" {
		t.Errorf("posts %+v, want both answers in order, the links with the last", w.posts)
	}
}

// slackMention has kai's line n typed to the agent, first written on Slack, and noted out.
func (w *threadWorld) slackMention(n string) {
	id := "slack-" + n
	w.add(domain.KindMessage, domain.MessageData{
		Role: domain.RolePerson, Text: "add a test", Source: domain.SourceTyped, ID: id,
		Origin: &domain.Origin{Surface: domain.SurfaceSlack, Account: "kai", Ref: "C1/2.0/1.0", URL: "https://x.slack.com/archives/C1/p20"},
	})
	w.add(domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, id)})
}

// A turn a Slack mention began, of tool calls and one published output and no words, still posts the links, once, under
// the mention, as a turn's end did before the thread got the answers.
func TestASlackMentionTurnWithOutputsAndNoWordsPostsTheLinksOnce(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.slackMention("1")
	w.heard("add a test")
	w.add(domain.KindTool, domain.ToolData{ID: "toolu_x", Name: "Bash", Status: domain.ToolCompleted})
	w.published("Report", 2, "https://results.example/7/report")
	end := w.endTurn("1")
	for range 2 {
		w.replica().TurnEnded(context.Background(), "t1", end)
	}
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].Key != domain.ReplyKey("slack-1") || w.posts[0].Full() != "[Report v2](https://results.example/7/report)" {
		t.Errorf("posts %+v, want the links once under the mention", w.posts)
	}
}

// A turn a Slack mention began that ended on words and published an output posts them together in the thread, once.
func TestASlackMentionTurnWithWordsAndOutputsPostsBothInTheThreadOnce(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.slackMention("1")
	w.heard("add a test")
	w.said("Added the test.")
	w.published("Report", 2, "https://results.example/7/report")
	end := w.endTurn("1")
	for range 2 {
		w.replica().TurnEnded(context.Background(), "t1", end)
	}
	w.logPosts()
	if len(w.posts) != 1 || w.posts[0].To.Ref != "C1/1.0/1.0" || w.posts[0].Full() != "Added the test.\n\n[Report v2](https://results.example/7/report)" {
		t.Errorf("posts %+v, want the words and the links in the thread", w.posts)
	}
}

// A turn a portal line began has no mention to put links under, as before: with outputs and no words it posts nothing.
func TestAPortalLineTurnWithOutputsAndNoWordsPostsNothing(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("try again?")
	w.heard("try again?")
	w.add(domain.KindTool, domain.ToolData{ID: "toolu_x", Name: "Bash", Status: domain.ToolCompleted})
	w.published("Report", 2, "https://results.example/7/report")
	w.replica().TurnEnded(context.Background(), "t1", w.endTurn("1"))
	w.logPosts()
	if len(w.posts) != 0 {
		t.Errorf("posts %+v, want none", w.posts)
	}
}
