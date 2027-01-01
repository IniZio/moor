package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheInboxStampChangesWithEveryAskRefusalAnswerDecisionAndSeenMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "t1"))
	stamp := func(p domain.Person) string {
		t.Helper()
		got, err := s.InboxStamp(ctx, p, domain.Sight{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	last := stamp("Mia")
	if again := stamp("Mia"); again != last {
		t.Fatalf("nothing changed, yet the stamp went from %q to %q", last, again)
	}
	changes := func(what string, write func() error) {
		t.Helper()
		if err := write(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got := stamp("Mia"); got == last {
			t.Errorf("%s left the stamp %q", what, got)
		} else {
			last = got
		}
	}
	var taskless domain.Ask
	changes("a proposal with no task", func() (err error) {
		taskless, err = s.AddAsk(ctx, domain.Ask{Key: "p1", Kind: domain.AskPropose, Text: "Say it plainly", From: "nightly"})
		return err
	})
	changes("an answer to it", func() error {
		_, err := s.AnswerAsk(ctx, "", taskless.ID, "dropped", "", "Mia")
		return err
	})
	hit := domain.BlockedHit{Task: "t1", Proxy: domain.BoxProxy, Host: "x.example", Port: 443, Method: "GET", Path: "/", Entry: "GET /", Reason: domain.DenyHost, At: time.Now()}
	changes("a refused request", func() error { return s.RecordBlocked(ctx, hit) })
	changes("the same request refused again", func() error { return s.RecordBlocked(ctx, hit) })
	blocked, err := s.BlockedRequests(ctx, "t1")
	if err != nil || len(blocked) != 1 {
		t.Fatalf("blocked %+v (%v), want one row", blocked, err)
	}
	ids := []domain.BlockedID{blocked[0].ID}
	changes("a dismissal", func() error { return s.DecideBlocked(ctx, ids, domain.Dismissed, "Mia", time.Now()) })
	changes("notify again", func() error { return s.NotifyAgain(ctx, ids) })
	var was map[domain.TaskID]time.Time
	changes("opening the task", func() (err error) {
		was, err = s.MarkAllSeen(ctx, "Mia", []domain.TaskID{"t1"})
		return err
	})
	changes("undoing the opening", func() error { return s.RestoreSeen(ctx, "Mia", was) })
	if err := s.MarkSeen(ctx, "Ken", "t1"); err != nil {
		t.Fatal(err)
	}
	if got := stamp("Mia"); got != last {
		t.Errorf("Ken opening a task moved Mia's stamp from %q to %q", last, got)
	}
}
