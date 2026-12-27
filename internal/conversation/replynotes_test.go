package conversation_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// replyRows are the agent's reply rows of the world.
func (w *replyWorld) replyRows() []domain.MessageData {
	var out []domain.MessageData
	for _, r := range w.rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil && d.Source == domain.SourceReply {
			out = append(out, d)
		}
	}
	return out
}

// A reply posted over a stale claim notes once on the task that the dead try's post may be in the thread already.
func TestAReplyOverAStaleClaimNotesTheEarlierPostOnce(t *testing.T) {
	const why = "Slack did not confirm the post, so it may be in the thread already"
	w := newReplyWorld(t)
	w.mention("7")
	w.earlier = why
	if said, err := w.replica().Reply(context.Background(), "t1", "Added."); err != nil || !strings.HasPrefix(said, "Posted on GitHub: ") {
		t.Fatalf("said %q %v, want it posted", said, err)
	}
	if _, err := w.replica().Reply(context.Background(), "t1", "Added."); err != nil {
		t.Fatal(err)
	}
	want := "github-comment-7: The reply to kai on GitHub was not posted: " + why
	if got := w.errors(); len(got) != 1 || got[0] != want {
		t.Errorf("notes %q, want one %q", got, want)
	}
	if rows := w.replyRows(); len(rows) != 1 || rows[0].Note != why+"." {
		t.Errorf("reply rows %+v, want one that says %q", rows, why+".")
	}
}

// A reply Slack posted in the channel, as its thread is gone, says so to the agent and on its row.
func TestAReplyPostedInTheChannelSaysSoToTheAgentAndOnItsRow(t *testing.T) {
	const moved = "the Slack message it answers was deleted, so the reply went to the channel"
	const sentence = "The Slack message it answers was deleted, so the reply went to the channel."
	w := newReplyWorld(t)
	w.mention("7")
	w.moved = moved
	said, err := w.replica().Reply(context.Background(), "t1", "Added.")
	if err != nil || !strings.HasPrefix(said, "Posted on GitHub: ") || !strings.Contains(said, "\n"+sentence+"\n") {
		t.Errorf("said %q %v, want the address then %q", said, err, sentence)
	}
	if rows := w.replyRows(); len(rows) != 1 || rows[0].Note != sentence {
		t.Errorf("reply rows %+v, want one that says %q", rows, sentence)
	}
	if got := w.errors(); len(got) != 0 {
		t.Errorf("notes %q, want none", got)
	}
}
