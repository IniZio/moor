package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// lostWake is a task service whose first write of a wake is lost, and which counts the lines typed when a wake is written.
type lostWake struct {
	Tasks
	link        *fakeLink
	lost        bool
	typedAtMove []int
}

func (l *lostWake) Report(ctx context.Context, id domain.TaskID, r task.Report) (task.Outcome, error) {
	if r.Kind == task.StartsEnded {
		l.typedAtMove = append(l.typedAtMove, len(l.link.sends))
		if !l.lost {
			l.lost = true
			return task.Outcome{}, errors.New("the write was lost")
		}
	}
	return l.Tasks.Report(ctx, id, r) //nolint:wrapcheck // a test double
}

// The line goes in only once the task runs again, so the agent never acts on it while its tools are still refused, and a
// lost write of the wake types nothing.
func TestAWakeTypesItsLineUnderAnIDOnlyOnceTheTaskRunsAgain(t *testing.T) {
	k, ended := startsRig(t)
	lw := &lostWake{Tasks: k.svc, link: k.link}
	k.h.c.cfg.Tasks = lw
	held := true
	k.h.c.cfg.KeyboardHeld = func(domain.TaskID) bool { return held }
	*ended = true
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForStarted() || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed after its wake was lost, want still waiting with none", got.State, len(k.link.sends))
	}
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s after the retry, want running", got.State)
	}
	if len(k.link.sends) != 0 {
		t.Fatalf("typed %+v into a terminal a person holds", k.link.sends)
	}
	held = false
	k.h.retypeWakeLines(context.Background())
	if s := k.link.sends; len(s) != 1 || s[0].ID == "" {
		t.Fatalf("sent %+v, want the line once under an id", s)
	}
	if len(lw.typedAtMove) != 2 || lw.typedAtMove[1] != 0 {
		t.Fatalf("lines typed at each wake write %v, want none before the task ran again", lw.typedAtMove)
	}
}
