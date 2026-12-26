package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestTheContainersLineSaysUntilWhenTheyAreKeptAndWhenTheyWereRemoved(t *testing.T) {
	ended := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	done := domain.Task{State: domain.Done, EndedAt: ended, KeepUntil: ended.Add(24 * time.Hour)}
	failed := done
	failed.State = domain.Failed
	noSession := failed
	noSession.KeepUntil = ended
	running := domain.Task{State: domain.Running}
	forever := domain.Task{State: domain.Done, EndedAt: ended}
	cases := map[string]struct {
		task  domain.Task
		newer bool
		now   time.Time
		want  string
	}{
		"the newest run inside its window":     {done, false, ended.Add(time.Hour), "Containers kept until Nov 30, 09:00 for follow-up."},
		"the newest run after its window":      {done, false, ended.Add(25 * time.Hour), "Containers removed Nov 30, 09:00. A message starts it again."},
		"an earlier run inside the 30 minutes": {done, true, ended.Add(10 * time.Minute), "Containers kept until Nov 29, 09:30 for follow-up."},
		"an earlier run after them":            {done, true, ended.Add(time.Hour), "Containers removed Nov 29, 09:30. A message starts it again."},
		"a failed task that had a session":     {failed, false, ended.Add(time.Hour), "Containers kept until Nov 30, 09:00 for follow-up."},
		"a task that failed before a session":  {noSession, false, ended, "Containers removed Nov 29, 09:00. A message starts it again."},
		"a running task":                       {running, false, ended, ""},
		"a window with no end":                 {forever, false, ended.Add(1000 * time.Hour), ""},
	}
	for name, c := range cases {
		if got := containersLine(c.task, c.newer, c.now, ""); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestTheContainersLineOfADoneTaskSaysItsBoxIsStopped(t *testing.T) {
	ended := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	done := domain.Task{State: domain.Done, EndedAt: ended, KeepUntil: ended.Add(24 * time.Hour)}
	failed := done
	failed.State = domain.Failed
	moved := func(at time.Time, s domain.BoxState) domain.EventRow {
		return domain.EventRow{Kind: domain.KindBox, At: at, Data: []byte(`{"gen":0,"home_commit":"","state":"` + string(s) + `"}`)}
	}
	stopped := []domain.EventRow{moved(ended.Add(time.Second), domain.BoxStopped)}
	starting := append(stopped, moved(ended.Add(time.Minute), domain.BoxStarting), moved(ended.Add(2*time.Minute), domain.BoxReady))
	again := append(starting, moved(ended.Add(time.Hour), domain.BoxStopped))
	now := ended.Add(2 * time.Hour)
	cases := map[string]struct {
		task domain.Task
		rows []domain.EventRow
		want string
	}{
		"stopped":                        {done, stopped, "Box stopped. It starts again when you send a message. Containers kept until Nov 30, 09:00 for follow-up."},
		"stopped again":                  {done, again, "Box stopped. It starts again when you send a message. Containers kept until Nov 30, 09:00 for follow-up."},
		"a runner that stops no Box":     {done, nil, "Containers kept until Nov 30, 09:00 for follow-up."},
		"a failed task keeps it running": {failed, nil, "Containers kept until Nov 30, 09:00 for follow-up."},
	}
	for name, c := range cases {
		box, _ := domain.BoxStateOf(c.rows)
		if got := containersLine(c.task, false, now, box); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

type refusingSteer struct{ TaskActions }

func (refusingSteer) Steer(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, domain.ErrRefused
}

func TestASteerToAStartingTaskSaysItHasNoLiveSessionYet(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{}, Act: refusingSteer{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Starting}}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/tasks/7/input", strings.NewReader(`{"text":"go on"}`))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "The task has no live session. It is starting.") || strings.Contains(w.Body.String(), "no longer") {
		t.Errorf("got %d %q", w.Code, w.Body.String())
	}
}

func TestASteerToAReleasedTaskIsRefusedWithTheWayOn(t *testing.T) {
	released := domain.Task{ID: "7", State: domain.Done}
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{}, Act: refusingSteer{}, Tasks: oneTask{t: released}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/tasks/7/input", strings.NewReader(`{"text":"go on"}`))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "This task can no longer be typed to. Re-run to continue.") {
		t.Errorf("got %d %q", w.Code, w.Body.String())
	}
}
