package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// inboxStamps follows Mia's stamp across writes.
type inboxStamps struct {
	t    *testing.T
	s    *Store
	last string
}

func (m *inboxStamps) of(p domain.Person) string {
	m.t.Helper()
	got, err := m.s.InboxStamp(context.Background(), p, domain.Sight{})
	if err != nil {
		m.t.Fatal(err)
	}
	return got
}

func (m *inboxStamps) changes(what string, write func() error) {
	m.t.Helper()
	if err := write(); err != nil {
		m.t.Fatalf("%s: %v", what, err)
	}
	if got := m.of("Mia"); got == m.last {
		m.t.Errorf("%s left the stamp %q", what, got)
	} else {
		m.last = got
	}
}

func TestTheInboxStampChangesWithEveryAskRefusalAnswerDecisionAndSeenMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "t1"))
	m := &inboxStamps{t: t, s: s}
	m.last = m.of("Mia")
	if again := m.of("Mia"); again != m.last {
		t.Fatalf("nothing changed, yet the stamp went from %q to %q", m.last, again)
	}
	changes := m.changes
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
	box, err := s.MakeBox(ctx, domain.Box{Owner: "Mia", Name: "api", State: domain.HeldBoxRunning, CreatedAt: time.Now(), ChangedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	m.last = m.of("Mia")
	changes("deleting a held Box", func() error { return s.SetBoxState(ctx, box.Key, "", domain.HeldBoxDeleted, time.Now()) })
	if err := s.MarkSeen(ctx, "Ken", "t1"); err != nil {
		t.Fatal(err)
	}
	if got := m.of("Mia"); got != m.last {
		t.Errorf("Ken opening a task moved Mia's stamp from %q to %q", m.last, got)
	}
}

func TestTheInboxStampStaysWhenADeciderClaimsAnAskOrItsNoticeIsSent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "t1"))
	ask, err := s.AddAsk(ctx, domain.Ask{Task: "t1", Key: "q1", Kind: domain.AskPropose, Text: "Say it plainly", From: "nightly"})
	if err != nil {
		t.Fatal(err)
	}
	m := &inboxStamps{t: t, s: s}
	was := m.of("Mia")
	claim, _, err := s.ClaimDecision(ctx, "t1", ask.ID, time.Minute)
	if err != nil || claim.Until.IsZero() {
		t.Fatalf("claim %+v (%v), want one", claim, err)
	}
	if err := s.ReleaseDecision(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.of("Mia"); got != was {
		t.Errorf("a claim, its release and a sent notice moved the stamp from %q to %q", was, got)
	}
}
