package machine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A setup that outlasts several callers is read by whoever asks next, as a shell command's box start does, and the
// agent's box_start that follows still hears how it went.
func TestASetupWhoseAnswerAnotherCallerTookIsStillToldToTheNextBoxStart(t *testing.T) {
	k, l, _ := prepareRig(t)
	l.gate = make(chan struct{})
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		_, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, "box_start main")
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a call that outlasts its limit: %v", err)
		}
	}
	read := make(chan BoxOutcome, 1)
	go func() {
		out, _ := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "a shell command")
		read <- out
	}()
	time.Sleep(30 * time.Millisecond)
	close(l.gate)
	if got := <-read; got.Result != BoxStartedNow {
		t.Fatalf("the shell command is told %+v", got)
	}
	k.h.wg.Wait()
	got := k.ensure("t1")
	if got.Setup == nil || got.Setup.Failed != "" || got.Setup.Took < 30*time.Millisecond {
		t.Fatalf("the next box_start is told %+v, want its setup worked with how long it took", got.Setup)
	}
	if got.Result != BoxWasRunning || len(l.sent()) != 2 {
		t.Errorf("the next box_start is told %+v after %d starts sent, want a Box already running", got.Result, len(l.sent()))
	}
}

func TestASetupThatFailedWhileAnotherCallerWasToldIsStillToldToTheNextBoxStart(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.gate, l.reply.SetupFailed = make(chan struct{}), "make: Error 2"
	read := make(chan BoxOutcome, 1)
	go func() {
		out, _ := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "a shell command")
		read <- out
	}()
	time.Sleep(20 * time.Millisecond)
	close(l.gate)
	if got := <-read; !strings.Contains(got.SetupFailed, "make: Error 2") {
		t.Fatalf("the shell command is told %+v", got)
	}
	got := k.ensure("t1")
	if got.Result != BoxWasRunning || got.SetupFailed != "" {
		t.Errorf("a shell command after is told %+v, want a running Box and no failure to print", got)
	}
	if got.Setup == nil || !strings.Contains(got.Setup.Failed, "make: Error 2") {
		t.Errorf("the next box_start is told %+v, want the failure", got.Setup)
	}
}

// A caller that has given up must not take the answer a live one waits for, even when the start ends as it leaves.
func TestACallerThatGaveUpDoesNotTakeTheAnswerOfAStartThatEnded(t *testing.T) {
	for range 12 {
		k, l, _ := prepareRig(t)
		l.gate = make(chan struct{})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		_, _ = k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, "")
		close(l.gate)
		k.h.wg.Wait()
		cancel()
		if _, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a call that gave up got %v", err)
		}
		if got := k.ensure("t1"); got.Result != BoxStartedNow || len(l.sent()) != 1 {
			t.Fatalf("the next call is told %+v after %d starts sent, want the first start's answer", got, len(l.sent()))
		}
	}
}

func TestARestartedBoxIsNotToldTheSetupOfItsEarlierRun(t *testing.T) {
	k, l, _ := prepareRig(t)
	if got := k.ensure("t1"); got.Setup == nil {
		t.Fatalf("the first start is told %+v, want its setup", got)
	}
	if err := k.h.c.StopBox(context.Background(), "t1", domain.MainBox); err != nil {
		t.Fatal(err)
	}
	l.reply.Started = true
	if got := k.ensure("t1"); got.Result != BoxStartedNow || got.Setup != nil {
		t.Errorf("a restart is told %+v, want no setup, which it did not run", got)
	}
}
