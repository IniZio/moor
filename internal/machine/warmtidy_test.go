package machine

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

func (*queueWarm) Tidy(context.Context, domain.RunnerID, bool, func(context.Context, []string) ([]string, error)) error {
	return nil
}

// tidyWarm is a warm service that asks the machine to remove its keys on each tidy and records what it learned.
type tidyWarm struct {
	queueWarm
	mu      sync.Mutex
	keys    []string
	busy    []string
	sweeps  []bool
	removed error
}

func (w *tidyWarm) Tidy(ctx context.Context, _ domain.RunnerID, sweep bool, remove func(context.Context, []string) ([]string, error)) error {
	busy, err := remove(ctx, w.keys)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy, w.removed = busy, err
	w.sweeps = append(w.sweeps, sweep)
	return err
}

func (w *tidyWarm) learned() ([]string, error, []bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.busy, w.removed, slices.Clone(w.sweeps)
}

// removeLink answers each warm.remove with reply, or with fail, and records the keys it was sent.
type removeLink struct {
	fakeLink
	reply wire.WarmRemoveReply
	fail  error
	sent  [][]string
}

func (l *removeLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	b, ok := body.(wire.WarmRemove)
	if !ok {
		return l.fakeLink.Open(ctx, op, body, out)
	}
	l.fakeLink.mu.Lock()
	l.sent = append(l.sent, b.Keys)
	l.fakeLink.mu.Unlock()
	if l.fail != nil {
		return nil, l.fail
	}
	*out.(*wire.WarmRemoveReply) = l.reply
	return nopStream{}, nil
}

func tidyHolding(t *testing.T, w Warm, l Link, proto int) (*holding, *tasktest.Clock) {
	t.Helper()
	clock := tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	c := NewControl(ControlConfig{Clock: clock, Warm: w, Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, proto: proto, log: c.cfg.Log, starting: map[domain.TaskID]bool{}}
	t.Cleanup(h.wg.Wait)
	return h, clock
}

func TestTheMachineIsAskedToRemoveTheKeysTheWarmServiceNamesAndTheServiceLearnsWhichAreBusy(t *testing.T) {
	w := &tidyWarm{keys: []string{"k1", "k2"}}
	l := &removeLink{reply: wire.WarmRemoveReply{Busy: []string{"k2"}, Gone: []wire.WarmGone{{Key: "k1"}}}}
	h, _ := tidyHolding(t, w, l, wire.ProtoWarm)
	if err := h.tidyWarm(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wg.Wait()
	busy, err, _ := w.learned()
	if err != nil || !slices.Equal(busy, []string{"k2"}) || len(l.sent) != 1 || !slices.Equal(l.sent[0], []string{"k1", "k2"}) {
		t.Errorf("the runner was sent %v and the service learned busy %v, %v", l.sent, busy, err)
	}
}

func TestTheServiceIsToldToSweepForDeadBuildsAtMostOnceAMinute(t *testing.T) {
	w := &tidyWarm{}
	h, clock := tidyHolding(t, w, &removeLink{}, wire.ProtoWarm)
	ctx := context.Background()
	for _, advance := range []time.Duration{0, 2 * time.Second, 30 * time.Second, 31 * time.Second, 2 * time.Second} {
		clock.Advance(advance)
		if err := h.tidyWarm(ctx); err != nil {
			t.Fatal(err)
		}
		h.wg.Wait()
	}
	if _, _, got := w.learned(); !slices.Equal(got, []bool{true, false, false, true, false}) {
		t.Errorf("sweeps %v, want one on the first tick and one a minute after", got)
	}
}

func TestARunnerBeforeTheWarmOpsIsNeverAskedToRemoveAnything(t *testing.T) {
	w := &tidyWarm{keys: []string{"k1"}}
	l := &removeLink{}
	h, _ := tidyHolding(t, w, l, wire.ProtoImages)
	if err := h.tidyWarm(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wg.Wait()
	if len(l.sent) != 0 {
		t.Errorf("a runner at protocol 2 was sent %v", l.sent)
	}
}

func TestARunnerThatDoesNotKnowTheOpKeepsTheRowsAndIsAskedNoMore(t *testing.T) {
	w := &tidyWarm{keys: []string{"k1"}}
	l := &removeLink{fail: &wire.Error{Code: wire.CodeUnknownOp, Msg: "warm.remove"}}
	h, _ := tidyHolding(t, w, l, wire.ProtoWarm)
	for range 3 {
		if err := h.tidyWarm(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.wg.Wait()
	}
	if _, err, _ := w.learned(); !errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
		t.Errorf("the service learned %v, want the runner's refusal, so it drops no row", err)
	}
	if len(l.sent) != 1 {
		t.Errorf("the runner was asked %d times, want once", len(l.sent))
	}
}
