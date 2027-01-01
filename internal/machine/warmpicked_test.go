package machine

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// pickTidyWarm picks as pickWarm does and tidies as tidyWarm does.
type pickTidyWarm struct {
	pickWarm
	tidy tidyWarm
}

func (w *pickTidyWarm) Tidy(ctx context.Context, m domain.RunnerID, sweep bool, remove func(context.Context, []string) ([]string, error)) error {
	return w.tidy.Tidy(ctx, m, sweep, remove)
}

// pickRemoveLink serves lazy Boxes as boxLink does and records the keys of each warm.remove.
type pickRemoveLink struct {
	*boxLink
	rmu  sync.Mutex
	asks [][]string
}

func (l *pickRemoveLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	b, ok := body.(wire.WarmRemove)
	if !ok {
		return l.boxLink.Open(ctx, op, body, out)
	}
	l.rmu.Lock()
	defer l.rmu.Unlock()
	l.asks = append(l.asks, slices.Clone(b.Keys))
	return nopStream{}, nil
}

func (l *pickRemoveLink) asked() [][]string {
	l.rmu.Lock()
	defer l.rmu.Unlock()
	return slices.Clone(l.asks)
}

func TestATidyNeverRemovesTheWarmStateABoxStartUnderWayChose(t *testing.T) {
	k, l := lazyRig(t)
	w := &pickTidyWarm{pickWarm: pickWarm{pick: k.h.c.cfg.Warm.(*pickWarm).pick}, tidy: tidyWarm{keys: []string{"3f9a2c77", "k9"}}}
	k.h.c.cfg.Warm = w
	rl := &pickRemoveLink{boxLink: l}
	k.h.link = rl
	k.taskOn("t1")
	l.gate = make(chan struct{})
	done := startHeld(t, k, l)
	tidyOnce(t, k.h)
	busy, _, _ := w.tidy.learned()
	if got := rl.asked(); len(got) != 1 || !slices.Equal(got[0], []string{"k9"}) || !slices.Contains(busy, "3f9a2c77") {
		t.Fatalf("while the Box start that chose 3f9a2c77 was under way the runner was asked %v and the service learned busy %v", got, busy)
	}
	close(l.gate)
	if got := <-done; got.Result != BoxStartedNow {
		t.Fatalf("the Box start got %+v", got)
	}
	tidyOnce(t, k.h)
	if got := rl.asked(); len(got) != 2 || !slices.Contains(got[1], "3f9a2c77") {
		t.Errorf("once the start ended the runner was asked %v, want 3f9a2c77 again, for the runner to judge", got)
	}
}

// startHeld starts t1's main Box in the background and returns once its box.start reached the runner, which holds it
// until l's gate opens.
func startHeld(t *testing.T, k *keepRig, l *boxLink) <-chan BoxOutcome {
	t.Helper()
	done := make(chan BoxOutcome, 1)
	go func() {
		out, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "")
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	for len(l.sent()) == 0 {
		time.Sleep(time.Millisecond)
	}
	return done
}

func tidyOnce(t *testing.T, h *holding) {
	t.Helper()
	if err := h.tidyWarm(context.Background()); err != nil {
		t.Fatal(err)
	}
	for h.tidying.Load() {
		time.Sleep(time.Millisecond)
	}
}
