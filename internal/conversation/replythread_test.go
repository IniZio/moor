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
}

func (w *threadWorld) ThreadOfTask(context.Context, domain.TaskID) (domain.ThreadKey, string, bool, error) {
	return domain.ThreadKey{Surface: "t", Ref: "r"}, "", !w.lonely, nil
}

func (w *threadWorld) Thread(context.Context, domain.ThreadKey) (domain.Thread, bool, error) {
	return domain.Thread{Line: &domain.MessageData{Origin: &domain.Origin{Surface: w.surface, Account: "kai", Ref: "C1/1.0/1.0", URL: "https://x.slack.com/archives/C1/p10"}}}, true, nil
}

func (w *threadWorld) TurnRows(_ context.Context, _ domain.TaskID, before int64, n int) ([]domain.EventRow, error) {
	var out []domain.EventRow
	for i := len(w.rows) - 1; i >= 0 && len(out) < n; i-- {
		if r := w.rows[i]; (before <= 0 || r.Seq < before) && domain.TurnRow(r) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (w *threadWorld) replica() *conversation.Replies {
	return conversation.NewReplies(conversation.ReplyDeps{Tasks: w, Rows: w, Messages: w, Failures: w, Replier: w, Threads: w, PublicURL: "https://moor.example"})
}

func (w *threadWorld) typed(text string) {
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: text, Source: domain.SourceTyped})
}

func (w *threadWorld) said(text string) {
	w.add(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: text, Source: domain.SourceTranscript, ID: "a-" + text})
}

func newThreadWorld(t *testing.T, surface string) *threadWorld {
	t.Helper()
	return &threadWorld{replyWorld: newReplyWorld(t), surface: surface}
}

// The answer of a turn no mention began goes to the thread's root under the turn's own claim, with the typed line quoted
// and the outputs the turn published linked, and the turn's end after it posts nothing more.
func TestATypedTurnIsAnsweredAtTheRootWithItsQuoteAndLinksOnce(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.turn("1")
	w.typed("try again?")
	w.published("Report", 2, "https://results.example/7/report")
	said, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	if err != nil || !strings.HasPrefix(said, "Posted on Slack, in the thread: ") {
		t.Fatalf("said %q, err %v", said, err)
	}
	if len(w.posts) != 1 {
		t.Fatalf("%d posts, want 1", len(w.posts))
	}
	got := w.posts[0]
	if got.Key != "reply-t1-2" || got.To.Ref != "C1/1.0/1.0" || got.Text != "It passes." || got.Links != "[Report v2](https://results.example/7/report)" || got.Unasked.Quote() != "> try again?  — mia@example.org, typed in moor" {
		t.Errorf("post %+v, want the root, the turn's claim, the quote, the words and the links", got)
	}
	w.turn("2")
	w.replica().TurnEnded(context.Background(), "t1")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 1 {
		t.Errorf("%d posts after the turn's end, want the one answer", len(w.posts))
	}
}

// A failed post of the answer leaves one row a person reads, the turn's end tries it again under the same claim, and the
// words that failed are the ones it posts.
func TestAFailedThreadAnswerLeavesARowAndTheTurnsEndPostsTheLastWords(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("try again?")
	w.fail = errors.New("Slack answered HTTP 502")
	_, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || !strings.HasPrefix(string(refused), "Not posted: Slack answered HTTP 502.") {
		t.Fatalf("err %v, want a refusal that says why", err)
	}
	if got := w.errors(); len(got) != 1 || got[0] != "t1-1: The reply to the thread on Slack was not posted: Slack answered HTTP 502" {
		t.Errorf("rows %q, want one that says what was not posted and why", got)
	}
	w.fail = nil
	w.said("It passes.")
	w.turn("1")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 1 || w.posts[0].Words() != "It passes." || w.posts[0].Key != "reply-t1-1" {
		t.Errorf("posts %+v, want the last words under the claim of the failed try", w.posts)
	}
}

// A turn that said nothing and published nothing posts nothing.
func TestASilentTurnPostsNothing(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.typed("anything?")
	w.turn("1")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 0 {
		t.Errorf("posts %+v, want none", w.posts)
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
	w.turn("2")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 0 {
		t.Errorf("posts %+v, want none", w.posts)
	}
}

func TestATaskWhoseThreadsRowIsMissingKeepsEveryRuleItHad(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.lonely = true
	w.typed("try again?")
	w.said("It passes.")
	w.turn("1")
	w.replica().TurnEnded(context.Background(), "t1")
	if _, err := w.replica().Reply(context.Background(), "t1", "x"); err == nil || len(w.posts) != 0 {
		t.Errorf("err %v, posts %+v, want the refusal and no post", err, w.posts)
	}
}
