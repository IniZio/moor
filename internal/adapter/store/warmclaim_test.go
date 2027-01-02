package store

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestOfClaimsAtTheSameTimeForOneHostOneWins(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx := context.Background()
	var rows []domain.WarmRow
	for i := range 8 {
		n := strconv.Itoa(i)
		w := domain.WarmRow{Repo: domain.Repo{Host: "forge.example", Path: domain.RepoPath("acme/r" + n)}, Machine: "m1", Key: "k" + n, QueuedAt: time.Unix(int64(i), 0)}
		if added, err := s.QueueWarm(ctx, w); err != nil || !added {
			t.Fatalf("queue %s: %v, %v", w.Key, added, err)
		}
		w.Task = domain.TaskID(n)
		rows = append(rows, w)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for _, w := range rows {
		wg.Go(func() {
			switch claimed, err := s.ClaimWarm(ctx, w); {
			case err != nil:
				t.Error(err)
			case claimed:
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if got := won.Load(); got != 1 {
		t.Errorf("%d claims won, want 1", got)
	}
}
