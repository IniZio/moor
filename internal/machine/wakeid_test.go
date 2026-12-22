package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// lostWake is a task service whose first write of a wake is lost after the line was typed.
type lostWake struct {
	Tasks
	lost bool
}

func (l *lostWake) Report(ctx context.Context, id domain.TaskID, r task.Report) (task.Outcome, error) {
	if r.Kind == task.StartsEnded && !l.lost {
		l.lost = true
		return task.Outcome{}, errors.New("the write was lost")
	}
	return l.Tasks.Report(ctx, id, r) //nolint:wrapcheck // a test double
}

func TestAWakeRetriedAfterALostWriteSendsItsLineUnderTheSameID(t *testing.T) {
	k, ended := startsRig(t)
	k.h.c.cfg.Tasks = &lostWake{Tasks: k.svc}
	*ended = true
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForStarted() {
		t.Fatalf("t1 is %s after its wake was lost, want still waiting", got.State)
	}
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s after the retry, want running", got.State)
	}
	if s := k.link.sends; len(s) != 2 || s[0].ID == "" || s[0].ID != s[1].ID {
		t.Fatalf("sent %+v, want the line twice under one id, so the runner types it once", s)
	}
}
