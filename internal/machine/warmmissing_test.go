package machine

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// warmGoneLink answers each box.start with the next of errs, then as boxLink does.
type warmGoneLink struct {
	*boxLink
	errs []error
}

func (l *warmGoneLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op == wire.KindBoxStart {
		l.mu.Lock()
		l.err = nil
		if len(l.errs) > 0 {
			l.err, l.errs = l.errs[0], l.errs[1:]
		}
		l.mu.Unlock()
	}
	return l.boxLink.Open(ctx, op, body, out)
}

var warmNotHere = &wire.Error{Code: wire.CodeWarmMissing, Msg: "up: docker: the warm state is not on this host: 3f9a2c77"}

func warmGoneRig(t *testing.T, errs ...error) (*keepRig, *warmGoneLink) {
	t.Helper()
	k, l := lazyRig(t)
	g := &warmGoneLink{boxLink: l, errs: errs}
	k.h.link = g
	k.taskOn("t1")
	return k, g
}

func (k *keepRig) noteCount(id domain.TaskID, text string) int {
	n := 0
	for _, r := range k.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && d.Text == text {
			n++
		}
	}
	return n
}

func TestABoxStartToldItsWarmStateIsNotOnTheHostForgetsItAndStartsTheBoxWithoutIt(t *testing.T) {
	k, l := warmGoneRig(t, warmNotHere)
	if got := k.ensure("t1"); got.Result != BoxStartedNow {
		t.Fatalf("the command got %+v, want the Box started", got)
	}
	starts := l.sent()
	if len(starts) != 2 || starts[0].Spec.Warm == nil || starts[1].Spec == nil || starts[1].Spec.Warm != nil || starts[1].Spec.Setup != "make setup" {
		t.Fatalf("box.start sent %+v, want a second start with the setup line and no warm state", starts)
	}
	if got := k.h.c.cfg.Warm.(*pickWarm).forgotten(); !slices.Equal(got, []string{"r1 3f9a2c77"}) {
		t.Errorf("forgot %q, want the state on r1", got)
	}
	if n := k.noteCount("t1", domain.NoteText(domain.PhaseWarm, domain.ColdMissing)); n != 1 {
		t.Errorf("%d notes say the warm state was missing, want 1", n)
	}
	if got := k.boxStates("t1"); !slices.Equal(got, []string{"starting:", "ready:"}) {
		t.Errorf("Box rows %q, want starting then ready", got)
	}
	if got := k.load("t1").State; got != domain.Running {
		t.Errorf("the task is %s, want running", got)
	}
}

func TestABoxStartWithoutTheMissingWarmStateThatFailsIsReportedAsAnyFailedStart(t *testing.T) {
	k, l := warmGoneRig(t, warmNotHere, &wire.Error{Code: wire.CodeInternal, Msg: "up: the Box would not start"})
	if got := k.ensure("t1"); got.Result != BoxStartFailed || got.Reason != "up: the Box would not start" {
		t.Fatalf("the command got %+v, want the second start's failure", got)
	}
	if n := len(l.sent()); n != 2 {
		t.Errorf("%d box.starts sent, want 2", n)
	}
	if got := k.boxStates("t1"); !slices.Equal(got, []string{"starting:", "failed:up: the Box would not start"}) {
		t.Errorf("Box rows %q", got)
	}
}

func TestAWarmStateTheSweepRemovedUnaskedIsForgotten(t *testing.T) {
	w := &tidyWarm{keys: []string{"k1"}}
	l := &removeLink{reply: wire.WarmRemoveReply{Gone: []wire.WarmGone{{Key: "k1"}, {Key: "k7", Volume: "moor-warm-k7"}}}}
	h, _ := tidyHolding(t, w, l, wire.ProtoWarm)
	if err := h.tidyWarm(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wg.Wait()
	if got := w.forgotten(); !slices.Equal(got, []string{"r1 k7"}) {
		t.Errorf("forgot %q, want only k7, which the service did not ask to remove", got)
	}
}
