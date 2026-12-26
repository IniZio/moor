package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// replyWorld is one task's rows and a surface that keeps each reply once by its key, as the GitHub adapter's marker does.
type replyWorld struct {
	t      *testing.T
	rows   []domain.EventRow
	posted map[string]domain.Reply
	posts  []domain.Reply
	fail   error
}

func newReplyWorld(t *testing.T) *replyWorld {
	t.Helper()
	return &replyWorld{t: t, posted: map[string]domain.Reply{}}
}

func (w *replyWorld) add(kind domain.EventKind, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		w.t.Fatal(err)
	}
	w.rows = append(w.rows, domain.EventRow{Task: "t1", Seq: int64(len(w.rows) + 1), Kind: kind, Data: b})
}

func (w *replyWorld) Load(context.Context, domain.TaskID) (domain.Task, error) {
	return domain.Task{ID: "t1", State: domain.Running, LastSeq: int64(len(w.rows))}, nil
}

func (w *replyWorld) EventsAfter(_ context.Context, _ domain.TaskID, after int64, limit int) ([]domain.EventRow, error) {
	var out []domain.EventRow
	for _, r := range w.rows {
		if r.Seq > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (w *replyWorld) RecordMessage(_ context.Context, _ domain.TaskID, d domain.MessageData) (task.Outcome, error) {
	w.add(domain.KindMessage, d)
	return task.Outcome{}, nil
}

func (w *replyWorld) ReplyFailed(_ context.Context, _ domain.TaskID, why string) (task.Outcome, error) {
	w.add(domain.KindError, domain.ErrorData{Text: why})
	return task.Outcome{}, nil
}

func (w *replyWorld) Reply(_ context.Context, r domain.Reply) (string, error) {
	if w.fail != nil {
		return "", w.fail
	}
	if _, ok := w.posted[r.Key]; !ok {
		w.posted[r.Key] = r
		w.posts = append(w.posts, r)
	}
	return "https://github.com/example-org/shop-web/pull/90#issuecomment-9" + r.Key[len(r.Key)-1:], nil
}

// replica is one portal replica's replies, over the shared rows and surface.
func (w *replyWorld) replica() *conversation.Replies {
	return conversation.NewReplies(conversation.ReplyDeps{Tasks: w, Rows: w, Messages: w, Failures: w, Replier: w, PublicURL: "https://moor.example"})
}

// mention has kai's comment n typed to the agent: held, then noted out.
func (w *replyWorld) mention(n string) {
	id := "github-comment-" + n
	w.add(domain.KindMessage, domain.MessageData{
		Role: domain.RolePerson, Text: "add a test", Source: domain.SourceTyped, ID: id, Held: domain.HeldScreen,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: n, URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-" + n},
	})
	w.add(domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, id)})
}

func (w *replyWorld) published(output string, rev int, url string) {
	w.add(domain.KindPublished, domain.PublishedData{Version: rev, Output: output, Rev: rev, Line: "done", EntryURL: url})
}

func (w *replyWorld) turn(n string) {
	w.add(domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseTurn, n)})
}

func (w *replyWorld) errors() []string {
	var out []string
	for _, r := range w.rows {
		var d domain.ErrorData
		if r.Kind == domain.KindError && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, d.Text)
		}
	}
	return out
}

func TestReplyAnswersTheNewestMentionOnceAcrossRetriesAndReplicas(t *testing.T) {
	w := newReplyWorld(t)
	w.mention("7")
	w.mention("8")
	w.published("Report", 2, "https://results.example/7/report")
	said, err := w.replica().Reply(context.Background(), "t1", "Added. The change is pushed.")
	if err != nil || !strings.HasPrefix(said, "Posted on GitHub: https://") {
		t.Fatalf("said %q, err %v", said, err)
	}
	if len(w.posts) != 1 {
		t.Fatalf("%d posts, want 1", len(w.posts))
	}
	got := w.posts[0]
	if got.Key != "reply-github-comment-8" || got.To.Ref != "8" || got.More != "https://moor.example/tasks/t1" {
		t.Errorf("reply %+v, want it under comment 8, the newest, with the task's page", got)
	}
	if got.Text != "Added. The change is pushed.\n\n[Report v2](https://results.example/7/report)" {
		t.Errorf("text %q, want the agent's words, then the outputs published since the mention", got.Text)
	}
	w.retryOnTwoReplicas("Added. The change is pushed.")
	if len(w.posts) != 1 {
		t.Errorf("%d posts after a retry on each of two replicas, want 1", len(w.posts))
	}
}

func (w *replyWorld) retryOnTwoReplicas(text string) {
	w.t.Helper()
	for _, again := range []*conversation.Replies{w.replica(), w.replica()} {
		said, err := again.Reply(context.Background(), "t1", text)
		if err != nil || !strings.HasPrefix(said, "Already replied on GitHub: https://") {
			w.t.Errorf("again: said %q, err %v", said, err)
		}
	}
}

func TestReplyRefusesATaskWithNoMentionAndSaysWhatToDo(t *testing.T) {
	w := newReplyWorld(t)
	_, err := w.replica().Reply(context.Background(), "t1", "Added.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != conversation.NoMention {
		t.Fatalf("err %v, want the refusal %q", err, conversation.NoMention)
	}
	w.add(domain.KindMessage, domain.MessageData{
		Role: domain.RolePerson, Text: "held, not typed", ID: "github-comment-3", Held: domain.HeldScreen,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: "3"},
	})
	if _, err := w.replica().Reply(context.Background(), "t1", "Added."); !errors.As(err, &refused) {
		t.Errorf("a mention the agent has not read yet: err %v, want a refusal", err)
	}
	if len(w.posts) != 0 {
		t.Errorf("posted %+v", w.posts)
	}
}

func TestAFailedReplyLeavesOneRowAPersonReadsAndTellsTheAgent(t *testing.T) {
	w := newReplyWorld(t)
	w.mention("7")
	w.fail = errors.New("GitHub answered 502")
	_, err := w.replica().Reply(context.Background(), "t1", "Added.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || !strings.HasPrefix(string(refused), "Not posted: GitHub answered 502.") {
		t.Fatalf("err %v, want a refusal that says why", err)
	}
	if got := w.errors(); len(got) != 1 || got[0] != "The reply to kai on GitHub was not posted: GitHub answered 502" {
		t.Errorf("rows %q, want one that says what was not posted and why", got)
	}
	w.fail = nil
	if said, err := w.replica().Reply(context.Background(), "t1", "Added."); err != nil || !strings.HasPrefix(said, "Posted on GitHub") {
		t.Errorf("the retry: said %q, err %v", said, err)
	}
}

func TestATurnWithNoReplyPostsTheOutputLinksOnce(t *testing.T) {
	w := newReplyWorld(t)
	w.published("Report", 1, "https://results.example/7/report-1")
	w.turn("1")
	w.mention("7")
	w.published("Report", 2, "https://results.example/7/report-2")
	w.published("orders.csv", 2, "https://results.example/7/orders-2")
	w.turn("2")
	w.replica().TurnEnded(context.Background(), "t1")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 1 {
		t.Fatalf("%d posts, want 1", len(w.posts))
	}
	want := "[Report v2](https://results.example/7/report-2) · [orders.csv v2](https://results.example/7/orders-2)"
	if w.posts[0].Text != want || w.posts[0].Key != "reply-github-comment-7" {
		t.Errorf("posted %+v, want %q under comment 7", w.posts[0], want)
	}
}

func TestATurnThatRepliedOrPublishedNothingPostsNothing(t *testing.T) {
	w := newReplyWorld(t)
	w.mention("7")
	w.turn("1")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 0 {
		t.Errorf("a turn with nothing to say posted %+v", w.posts)
	}
	w.mention("8")
	w.published("Report", 1, "https://results.example/7/report-1")
	if _, err := w.replica().Reply(context.Background(), "t1", "Done."); err != nil {
		t.Fatal(err)
	}
	w.turn("2")
	w.replica().TurnEnded(context.Background(), "t1")
	if len(w.posts) != 1 || w.posts[0].Text != "Done.\n\n[Report v1](https://results.example/7/report-1)" {
		t.Errorf("posts %+v, want only the agent's reply", w.posts)
	}
}

func TestAFailedTurnLineLeavesOneRow(t *testing.T) {
	w := newReplyWorld(t)
	w.mention("7")
	w.published("", 1, "https://results.example/7/1")
	w.turn("1")
	w.fail = errors.New("GitHub answered 403, Resource not accessible by integration")
	w.replica().TurnEnded(context.Background(), "t1")
	if got := w.errors(); len(got) != 1 || got[0] != "The reply to kai on GitHub was not posted: GitHub answered 403, Resource not accessible by integration" {
		t.Errorf("rows %q", got)
	}
}
