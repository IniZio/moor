package machine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type endedWarm struct {
	queueWarm
	mu2   sync.Mutex
	got   []domain.WarmState
	fails []string
}

func (e *endedWarm) Done(ctx context.Context, b domain.WarmBuild, got domain.WarmState, failure string) error {
	e.mu2.Lock()
	e.got, e.fails = append(e.got, got), append(e.fails, failure)
	e.mu2.Unlock()
	return e.queueWarm.Done(ctx, b, got, failure)
}

type outputLink struct {
	warmLink
	reply wire.WarmState
}

func (l *outputLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if b, ok := body.(wire.WarmBuild); ok && l.fail[b.Key] == nil {
		l.sent <- b
		out.(*wire.WarmBuildReply).State = l.reply
		return nopStream{}, nil
	}
	return l.warmLink.Open(ctx, op, body, out)
}

func TestTheOutputAndSizeOfAWarmBuildReachTheRowAndAFailureSplitsItsReasonFromItsOutput(t *testing.T) {
	q := &endedWarm{queueWarm: queueWarm{queue: []domain.WarmBuild{build("k1"), build("k2")}}}
	fail := &wire.Error{Code: wire.CodeInternal, Msg: "set up with make setup: boom; make: Error 2\nline one\nboom\nmake: Error 2"}
	l := &outputLink{
		warmLink: warmLink{release: make(chan struct{}), sent: make(chan wire.WarmBuild, 4), fail: map[string]error{"k2": fail}},
		reply:    wire.WarmState{Key: "k1", Image: "img", BuiltAt: time.Now(), Output: "installed\ndone", ImageBytes: 123},
	}
	h := warmHolding(t, q, l, wire.ProtoWarm)
	ctx := context.Background()
	for _, key := range []string{"k1", "k2"} {
		if err := h.warmBuild(ctx); err != nil {
			t.Fatal(err)
		}
		if key == "k2" {
			l.release <- struct{}{}
		}
		h.wg.Wait()
	}
	if got := q.got[0]; got.Output != "installed\ndone" || got.ImageBytes != 123 || q.fails[0] != "" {
		t.Errorf("the ready build ended as %+v, failure %q", got, q.fails[0])
	}
	if q.fails[1] != "set up with make setup: boom; make: Error 2" || q.got[1].Output != "line one\nboom\nmake: Error 2" {
		t.Errorf("the failed build ended as %+v, failure %q", q.got[1], q.fails[1])
	}
}
