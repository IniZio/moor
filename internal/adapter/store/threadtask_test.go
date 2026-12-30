package store

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestThePullOpenerIsTheTaskThatOpenedThePullRequestOnItsRepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	ranTask(t, s, "opener", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 3)))
	if id, ok, err := s.PullOpener(ctx, shop, 3); err != nil || !ok || id != "opener" {
		t.Fatalf("PullOpener(#3) = %q, %v, %v; want the task that opened it", id, ok, err)
	}
	if id, ok, err := s.PullOpener(ctx, shop, 4); err != nil || ok {
		t.Errorf("PullOpener(#4), a pull request no task opened = %q, %v, %v; want none", id, ok, err)
	}
	other := domain.Repo{Host: "github.com", Path: "acme/blog"}
	if id, ok, err := s.PullOpener(ctx, other, 3); err != nil || ok {
		t.Errorf("PullOpener on another repository's #3 = %q, %v, %v; want none", id, ok, err)
	}
}

// Eight transactions open one GitHub thread at once: one opens it, and each other waits for it and finds it taken.
func TestEightTransactionsOpeningOneGitHubThreadAtOnceOpenItOnce(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	k := domain.Comment{Repo: shop, Number: 40}.ThreadKey("github")
	var wg sync.WaitGroup
	opened := make([]bool, 8)
	errs := make([]error, len(opened))
	for i := range opened {
		wg.Go(func() {
			errs[i] = s.InTx(context.Background(), func(tx *Store) error {
				var err error
				opened[i], err = tx.OpenThread(context.Background(), k, waitingOn(domain.Person(string(rune('a'+i)))), time.Now())
				return err
			})
		})
	}
	wg.Wait()
	won := 0
	for i := range opened {
		if errs[i] != nil {
			t.Errorf("racer %d: %v", i, errs[i])
		}
		if opened[i] {
			won++
		}
	}
	if won != 1 {
		t.Fatalf("%d of %d transactions opened one thread, want 1", won, len(opened))
	}
}

func TestTheWaitingDeliveryOfACommentIsFoundByItsMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mark := domain.Comment{ID: 555, AuthorID: 4242, Surface: "GitHub"}.WaitMark()
	for _, ev := range []domain.InboundEvent{
		{Source: "github", DeliveryID: "d-1", Event: "issue_comment", Outcome: "waiting: not connected " + mark},
		{Source: "github", DeliveryID: "d-2", Event: "issue_comment", Outcome: "waiting: not connected (comment 5556 by GitHub user 4242)"},
	} {
		if _, err := s.RecordInbound(ctx, ev); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishInbound(ctx, ev.Source, ev.DeliveryID, ev.Outcome); err != nil {
			t.Fatal(err)
		}
	}
	delivery, outcome, ok, err := s.WaitingDelivery(ctx, "github", mark)
	if err != nil || !ok || delivery != "d-1" || outcome != "waiting: not connected "+mark {
		t.Fatalf("WaitingDelivery = %q, %q, %v, %v; want d-1", delivery, outcome, ok, err)
	}
	if _, _, ok, err := s.WaitingDelivery(ctx, "github", "(comment 1 by GitHub user 1)"); err != nil || ok {
		t.Fatalf("a mark no delivery holds = %v, %v; want none", ok, err)
	}
}
