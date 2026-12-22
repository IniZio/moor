package inbound_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

func (w *startWorld) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	if id == "100" {
		return []domain.ResultVersion{{N: 1, Line: "map of 4 features", EntryURL: "https://moor.example/results/100/1"}}, nil
	}
	return nil, nil
}

// waiter is the task service as a wait for started tasks reaches it.
type waiter struct{ waited []domain.TaskID }

func (w *waiter) WaitForStarted(_ context.Context, id domain.TaskID) (task.Outcome, error) {
	w.waited = append(w.waited, id)
	return task.Outcome{}, nil
}

func (w *startWorld) waitService(wt *waiter) *inbound.Service {
	return inbound.New(inbound.Deps{Specs: w, Allowed: w, Numbers: w, Tasks: w, Branches: w, Callers: w, Waits: wt})
}

func TestAWaitForStartedTasksThatStillRunMovesTheCallerToWaitingAndNamesThem(t *testing.T) {
	w, wt := newStartWorld("Project map"), &waiter{}
	if _, err := w.start(caller(), "Project map", "x"); err != nil {
		t.Fatal(err)
	}
	got, err := w.waitService(wt).WaitForStarted(context.Background(), caller())
	if err != nil || got.Line != "" || len(got.Live) != 1 || got.Live[0].ID != "100" {
		t.Fatalf("got %+v, %v; want task 100 waited for", got, err)
	}
	if len(wt.waited) != 1 || wt.waited[0] != "41" {
		t.Fatalf("waited %v, want the caller moved to waiting", wt.waited)
	}
}

func TestAWaitForStartedTasksThatAllEndedAnswersAtOnceWithTheirResults(t *testing.T) {
	w, wt := newStartWorld("Project map"), &waiter{}
	if _, err := w.start(caller(), "Project map", "x"); err != nil {
		t.Fatal(err)
	}
	w.tasks[0].State = domain.Done
	got, err := w.waitService(wt).WaitForStarted(context.Background(), caller())
	want := domain.StartsEndedPrefix + " Project map #100 done, result: map of 4 features https://moor.example/results/100/1."
	if err != nil || got.Line != want || len(wt.waited) != 0 {
		t.Fatalf("got %+v, %v, waited %v; want the line at once and no wait", got, err, wt.waited)
	}
	if line, ended, err := inbound.StartsEnded(context.Background(), w, "41"); err != nil || !ended || line != want {
		t.Fatalf("the wake line %q, %v, %v", line, ended, err)
	}
}

func TestAWaitOfATaskThatStartedNoneAnswersAtOnce(t *testing.T) {
	w, wt := newStartWorld("Project map"), &waiter{}
	got, err := w.waitService(wt).WaitForStarted(context.Background(), caller())
	if err != nil || got.Line == "" || len(wt.waited) != 0 {
		t.Fatalf("got %+v, %v, waited %v", got, err, wt.waited)
	}
}

func TestAPortalWithNoWaitRefusesAWaitForStartedTasks(t *testing.T) {
	w := newStartWorld("Project map")
	if _, err := w.start(caller(), "Project map", "x"); err != nil {
		t.Fatal(err)
	}
	svc := inbound.New(inbound.Deps{Specs: w, Callers: w})
	if _, err := svc.WaitForStarted(context.Background(), caller()); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want refused", err)
	}
}
