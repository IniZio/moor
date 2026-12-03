package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestOnlyOneReplicaIsToldTheHomeMoved(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	home := domain.Repo{Host: "github.com", Path: "acme/team-home"}
	for i, st := range []struct {
		commit, from domain.Commit
		moved        bool
	}{{"c1", "", false}, {"c1", "", false}, {"c2", "c1", true}, {"c2", "", false}, {"c1", "c2", true}} {
		if from, moved, err := s.MoveHomeHead(ctx, home, st.commit); err != nil || moved != st.moved || (moved && from != st.from) {
			t.Fatalf("step %d to %s: from %q moved %v, %v", i, st.commit, from, moved, err)
		}
	}
}

func TestAHeldOutRunIsJudgedOnce(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	run := domain.HeldOutRun{From: "c1", To: "c2", Tries: []domain.TryID{4, 5}, Task: "7"}
	for _, r := range []domain.HeldOutRun{run, {From: "c0", To: "c2"}} {
		if err := s.AddHeldOut(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.PendingHeldOuts(ctx); err != nil || len(got) != 1 || got[0].From != "c1" || got[0].Task != "7" || !slices.Equal(got[0].Tries, run.Tries) {
		t.Fatalf("pending %+v, %v", got, err)
	}
	first, err1 := s.SetHeldOut(ctx, "c2", "", domain.HeldOutLost, "")
	second, err2 := s.SetHeldOut(ctx, "c2", "", domain.HeldOutLost, "")
	if !first || second || err1 != nil || err2 != nil {
		t.Fatalf("claims %v %v, %v %v, want the first only", first, second, err1, err2)
	}
	if got, err := s.PendingHeldOuts(ctx); err != nil || len(got) != 0 {
		t.Fatalf("a judged run is still pending: %+v, %v", got, err)
	}
}

func TestATasksHeldOutRunsCarryTheirVerdict(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := s.AddHeldOut(ctx, domain.HeldOutRun{From: "c1", To: "c2", Tries: []domain.TryID{4}, Task: "7", Pull: 12}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetHeldOut(ctx, "c2", "", domain.HeldOutLost, "moor/held-out-revert-c2"); err != nil {
		t.Fatal(err)
	}
	got, err := s.HeldOutsOf(ctx, "7")
	if err != nil || len(got) != 1 || got[0].Pull != 12 || got[0].Verdict != domain.HeldOutLost || got[0].Change != "moor/held-out-revert-c2" {
		t.Fatalf("held-out runs of task 7: %+v, %v", got, err)
	}
	if got, err := s.HeldOutsOf(ctx, "8"); err != nil || len(got) != 0 {
		t.Fatalf("held-out runs of task 8: %+v, %v", got, err)
	}
}

func TestAHeldOutRunIsFoundByItsTryAndKeepsWhenItWasKept(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := s.AddHeldOut(ctx, domain.HeldOutRun{From: "c1", To: "c2", Tries: []domain.TryID{4, 5}}); err != nil {
		t.Fatal(err)
	}
	run, ok, err := s.HeldOutOfTry(ctx, 5)
	if err != nil || !ok || run.To != "c2" || run.At.IsZero() {
		t.Fatalf("the run of try 5: %+v, %v, %v", run, ok, err)
	}
	if _, ok, err := s.HeldOutOfTry(ctx, 9); err != nil || ok {
		t.Fatalf("the run of try 9: %v, %v, want none", ok, err)
	}
}

func TestRecentRunsAreRealRunsOnOtherRepositoriesAndAProposalNamesItsRepository(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop, docs := domain.Repo{Host: "forge.example", Path: "acme/shop"}, domain.Repo{Host: "forge.example", Path: "acme/docs"}
	for i, id := range []string{"old", "new", "shop", "draft", "tried", "live"} {
		tk := newTask(id, domain.Revision("r"+id))
		tk.Repo, tk.State, tk.EndedAt = docs, domain.Done, time.Unix(int64(i+1), 0).UTC()
		switch id {
		case "shop":
			tk.Repo = shop
		case "draft":
			tk.DraftOf = "review"
		case "tried":
			tk.Event.Group = tk.Event.Group.ForTry("tried")
		case "live":
			tk.State, tk.EndedAt = domain.Running, time.Time{}
		}
		mustCreate(t, s, tk)
	}
	got, err := s.RecentRuns(ctx, "review", 5, shop)
	if err != nil || len(got) != 2 || got[0].ID != "new" || got[1].ID != "old" {
		t.Fatalf("recent runs %+v, %v", got, err)
	}
	if _, err := s.AddAsk(ctx, domain.Ask{Task: "shop", Key: "k1", Kind: domain.AskPropose, Text: "x", Change: "https://github.com/acme/team-home/pull/12"}); err != nil {
		t.Fatal(err)
	}
	home := domain.Repo{Host: "github.com", Path: "acme/team-home"}
	if id, repo, err := s.ProposedFrom(ctx, home, 12); err != nil || id != "shop" || repo != shop {
		t.Fatalf("pull 12 came from %v %v, %v", id, repo, err)
	}
	if id, _, err := s.ProposedFrom(ctx, home, 1); err != nil || id != "" {
		t.Fatalf("pull 1, which no task proposed: %v, %v", id, err)
	}
}
