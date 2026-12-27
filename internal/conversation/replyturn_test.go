package conversation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

const leak = "proxy refused host internal.corp; secret NAME DB_PASSWORD missing"

// A GitHub mention in a task a Slack thread started, answered with no reply call: the pull request, which may be public,
// gets only the links to the outputs, and the agent's last words go nowhere.
func TestAGitHubMentionInASlackBornTaskGetsOnlyTheLinks(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.mention("7")
	w.said(leak)
	w.published("Report", 2, "https://results.example/7/report")
	w.turn("1")
	w.replica().TurnEnded(context.Background(), "t1")
	for _, p := range w.posts {
		t.Logf("posted on %s under %s: %q", p.To.Surface, p.Key, p.Full())
	}
	if len(w.posts) != 1 || w.posts[0].To.Surface != "GitHub" || w.posts[0].Full() != "[Report v2](https://results.example/7/report)" {
		t.Errorf("posts %+v, want one comment on GitHub with only the links", w.posts)
	}
}

// The reply tool in that turn answers on GitHub, as it does in a task with no thread.
func TestTheReplyToolAnswersAGitHubMentionOnGitHubInASlackBornTask(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.mention("7")
	said, err := w.replica().Reply(context.Background(), "t1", "Added the test.")
	if err != nil || len(w.posts) != 1 || w.posts[0].To.Surface != "GitHub" || w.posts[0].Key != "reply-github-comment-7" || w.posts[0].Full() != "Added the test." {
		t.Fatalf("said %q, err %v, posts %+v, want the answer on GitHub under the mention", said, err, w.posts)
	}
	if said, err := w.replica().Reply(context.Background(), "t1", "And more."); err != nil || len(w.posts) != 1 || said != "Already replied on GitHub: https://github.com/example-org/shop-web/pull/90#issuecomment-97\n" {
		t.Errorf("second reply said %q, err %v, posts %d, want the answer already given on GitHub and no post", said, err, len(w.posts))
	}
}

// A second reply call in a turn of a thread posts nothing, keeps no row, and is told so: only a post made now says Posted.
func TestASecondReplyInATurnIsRefusedAndOnlyAPostMadeNowSaysPosted(t *testing.T) {
	w := newThreadWorld(t, domain.SurfaceSlack)
	w.turn("1")
	w.typed("try again?")
	first, err := w.replica().Reply(context.Background(), "t1", "It passes.")
	if err != nil || first == "" {
		t.Fatalf("first reply said %q, err %v", first, err)
	}
	rows := len(w.rows)
	said, err := w.replica().Reply(context.Background(), "t1", "One more thing.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != conversation.TurnAnswered || said != "" {
		t.Errorf("second reply said %q, err %v, want the refusal %q", said, err, conversation.TurnAnswered)
	}
	if len(w.posts) != 1 || len(w.rows) != rows {
		t.Errorf("%d posts, %d new rows, want the one answer and no row", len(w.posts), len(w.rows)-rows)
	}
}
