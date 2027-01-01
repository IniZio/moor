package machine

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (*queueWarm) Known(context.Context, domain.RunnerID) ([]string, error) { return nil, nil }

// knownWarm tidies as tidyWarm does and names keys as the machine's rows, or fails with err.
type knownWarm struct {
	tidyWarm
	rows []string
	err  error
}

func (w *knownWarm) Known(context.Context, domain.RunnerID) ([]string, error) {
	return slices.Clone(w.rows), w.err
}

// knownLink records each warm.remove it is sent.
type knownLink struct {
	fakeLink
	kmu  sync.Mutex
	sent []wire.WarmRemove
}

func (l *knownLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	b, ok := body.(wire.WarmRemove)
	if !ok {
		return l.fakeLink.Open(ctx, op, body, out)
	}
	l.kmu.Lock()
	defer l.kmu.Unlock()
	l.sent = append(l.sent, b)
	return nopStream{}, nil
}

func (l *knownLink) bodies() []wire.WarmRemove {
	l.kmu.Lock()
	defer l.kmu.Unlock()
	return slices.Clone(l.sent)
}

func tidyAt(t *testing.T, h *holding) {
	t.Helper()
	if err := h.tidyWarm(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wg.Wait()
}

func TestASweepNamesTheKeysOfTheMachinesRowsAndOfStartsUnderWayAndAPlainPassNamesNone(t *testing.T) {
	w := &knownWarm{tidyWarm: tidyWarm{keys: []string{"k9"}}, rows: []string{"k2", "k1"}}
	l := &knownLink{}
	h, clock := tidyHolding(t, w, l, wire.ProtoWarmKnown)
	held := h.pick(domain.WarmState{Key: "k3"})
	h.pick(domain.WarmState{Key: "k1"})
	tidyAt(t, h)
	clock.Advance(2 * time.Second)
	tidyAt(t, h)
	h.unpick(held)
	clock.Advance(time.Minute)
	tidyAt(t, h)
	got := l.bodies()
	if len(got) != 3 {
		t.Fatalf("the runner was sent %+v, want three passes", got)
	}
	if got[0].Known == nil || !slices.Equal(*got[0].Known, []string{"k1", "k2", "k3"}) {
		t.Errorf("the first sweep named %v, want k1, k2 and k3 once each", got[0].Known)
	}
	if got[1].Known != nil {
		t.Errorf("a pass that is no sweep named %v, want none", *got[1].Known)
	}
	if got[2].Known == nil || !slices.Equal(*got[2].Known, []string{"k1", "k2"}) {
		t.Errorf("once the start that held k3 ended, the sweep named %v, want k1 and k2", got[2].Known)
	}
}

func TestASweepOfAMachineWithNoRowsNamesAnEmptyListAndOneWhoseRowsCannotBeReadNamesNone(t *testing.T) {
	w := &knownWarm{}
	l := &knownLink{}
	h, clock := tidyHolding(t, w, l, wire.ProtoWarmKnown)
	tidyAt(t, h)
	w.err = errors.New("the store is down")
	clock.Advance(time.Minute)
	tidyAt(t, h)
	got := l.bodies()
	if len(got) != 2 || got[0].Known == nil || len(*got[0].Known) != 0 || got[1].Known != nil {
		t.Errorf("the runner was sent %+v, want an empty list, then none", got)
	}
}

func TestARunnerBeforeProtoWarmKnownIsNeverSentTheKnownKeys(t *testing.T) {
	w := &knownWarm{rows: []string{"k1"}}
	l := &knownLink{}
	h, _ := tidyHolding(t, w, l, wire.ProtoBoxRepo)
	tidyAt(t, h)
	if got := l.bodies(); len(got) != 1 || got[0].Known != nil {
		t.Errorf("a runner at ProtoBoxRepo was sent %+v, want a sweep with no known keys", got)
	}
}
