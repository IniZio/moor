package machine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A desk stops waiting for a start whose setup outlasts its call. The start goes on, and the next start of the Box
// hears what it came to instead of starting it again.
func TestAPrepareWhoseSetupOutlastsTheCallIsSavedAndTheNextStartHearsIt(t *testing.T) {
	k, l, w := prepareRig(t)
	l.gate = make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a start that outlasts its call: %v", err)
	}
	close(l.gate)
	k.h.wg.Wait()
	if w.prep.Phase != domain.WarmReady {
		t.Fatalf("state %+v once setup ended with nobody waiting, want it offered", w.prep)
	}
	if got := k.ensure("t1"); got.Result != BoxStartedNow || got.SetupFailed != "" || len(l.sent()) != 1 {
		t.Errorf("the next start is told %+v after %d starts sent, want the first start's answer", got, len(l.sent()))
	}
	if got := k.ensure("t1"); got.Result != BoxWasRunning || len(l.sent()) != 2 {
		t.Errorf("a start after the answer was heard: %+v after %d starts sent", got, len(l.sent()))
	}
}

func TestASetupThatFailedWithNobodyWaitingIsToldToTheNextStart(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.gate, l.reply.SetupFailed = make(chan struct{}), "make: Error 2"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a start that outlasts its call: %v", err)
	}
	close(l.gate)
	k.h.wg.Wait()
	if got := k.ensure("t1"); !strings.Contains(got.SetupFailed, "make: Error 2") || len(l.sent()) != 1 {
		t.Errorf("the next start is told %+v after %d starts sent, want the setup failure", got, len(l.sent()))
	}
}
