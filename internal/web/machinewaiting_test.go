package web

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestADrainingMachineCountsATaskWaitingForItsStartedTasksAsOneToFinish(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	m := domain.Machine{ID: "m1", Name: "host-a", PubKey: []byte{1}, DrainingSince: now, Waiting: 1}
	if v := machineViewOf(m, "", nil, now); v.Tasks != 1 || v.Detail != "finishes 1 task, takes no new ones" {
		t.Errorf("tasks %d, detail %q; want the waiting task counted", v.Tasks, v.Detail)
	}
	m.DrainingSince, m.Holder, m.HeardAt = time.Time{}, "replica-1", now
	if v := machineViewOf(m, "", nil, now); v.Detail == "idle" {
		t.Errorf("a machine with a waiting task reads idle")
	}
}

func TestTheMachinesAPICountsATaskWaitingForItsStartedTasksAsRunningOnIt(t *testing.T) {
	m := domain.Machine{ID: "m1", Name: "host-a", PubKey: []byte{1}, Running: 1, Waiting: 1}
	if got := (&server{}).jsonMachineOf(httptest.NewRequest("GET", "/api/machines", nil), m, nil); got.Running != 2 {
		t.Errorf("running %d, want 2: the task holding a slot and the one waiting for its started tasks", got.Running)
	}
}
