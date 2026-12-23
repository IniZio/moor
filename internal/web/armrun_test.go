package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type armListed struct{ linkTasks }

func (armListed) ListTasks(context.Context, domain.TaskFilter) (domain.TaskList, error) {
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	tried := domain.Task{ID: "8", Repo: repo, StartedBy: "Mia", State: domain.Running, ArmRun: "8"}
	plain := domain.Task{ID: "9", Repo: repo, StartedBy: "Mia", State: domain.Running}
	return domain.TaskList{Items: []domain.TaskListing{{Task: tried}, {Task: plain}}}, nil
}

func TestTheTaskListShowsTheArmRunOfATriedTaskAndLeavesItOutOfAPlainOne(t *testing.T) {
	s := &server{deps: Deps{Tasks: armListed{}}}
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req = req.WithContext(context.WithValue(req.Context(), personKey{}, domain.Person("Mia")))
	w := httptest.NewRecorder()
	s.listTasks(w, req)
	var got struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Tasks) != 2 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got.Tasks[0]["arm_run"] != "8" {
		t.Errorf("the tried task is listed with arm_run %v, want 8", got.Tasks[0]["arm_run"])
	}
	if _, has := got.Tasks[1]["arm_run"]; has {
		t.Errorf("the plain task is listed with arm_run %v, want no such key", got.Tasks[1]["arm_run"])
	}
}

func TestTheTaskSnapshotShowsTheArmRunOfATriedTaskAndLeavesItOutOfAPlainOne(t *testing.T) {
	for _, c := range []struct {
		task domain.Task
		want any
	}{
		{domain.Task{ID: "7", State: domain.Running, ArmRun: "7"}, "7"},
		{domain.Task{ID: "7", State: domain.Running}, nil},
	} {
		h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{}, Tasks: laterWrite{oneTask{t: c.task}}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/api/tasks/7", nil)
		r.Header.Set("X-User", "Mia")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var snap struct {
			Task map[string]any `json:"task"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil || w.Code != http.StatusOK {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
		if got, has := snap.Task["arm_run"]; got != c.want || has != (c.want != nil) {
			t.Errorf("the snapshot of a task with arm run %q shows arm_run %v, want %v", c.task.ArmRun, got, c.want)
		}
	}
}
