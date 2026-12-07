package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type forYouTasks struct{ linkTasks }

func (forYouTasks) ListTasks(context.Context, domain.TaskFilter) (domain.TaskList, error) {
	ended := domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, StartedBy: "Mia", State: domain.Done, EndedAt: start}
	running := domain.Task{ID: "8", Repo: ended.Repo, StartedBy: "Mia", State: domain.Running}
	return domain.TaskList{Items: []domain.TaskListing{{Task: running}, {Task: ended}}}, nil
}

type forYouNotify struct{ Notify }

func (forYouNotify) InboxOf(context.Context, domain.Person, time.Time) (domain.InboxRead, error) {
	ended := domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, StartedBy: "Mia", State: domain.Done, EndedAt: start}
	running := domain.Task{ID: "8", Repo: ended.Repo, StartedBy: "Mia", State: domain.Running}
	return domain.InboxRead{Tasks: []domain.Task{running, ended}}, nil
}

func (forYouNotify) Seen(context.Context, domain.Person, []domain.TaskID) (map[domain.TaskID]time.Time, error) {
	return nil, nil
}

func (forYouNotify) Watches(context.Context) (map[domain.Person]domain.Watches, error) {
	return nil, nil
}
func (forYouNotify) KnownPeople(context.Context) ([]domain.Person, error) { return nil, nil }

func listAs(t *testing.T, query string) []map[string]any {
	t.Helper()
	s := &server{deps: Deps{Tasks: forYouTasks{}, Notify: forYouNotify{}}}
	req := httptest.NewRequest(http.MethodGet, "/api/tasks"+query, nil)
	req = req.WithContext(context.WithValue(req.Context(), personKey{}, domain.Person("Mia")))
	w := httptest.NewRecorder()
	s.listTasks(w, req)
	var got struct{ Tasks []map[string]any }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return got.Tasks
}

func TestTheTaskListForYouKeepsWhatHoldsThePersonWithItsReason(t *testing.T) {
	got := listAs(t, "?for=you")
	if len(got) != 1 || got[0]["id"] != "7" || got[0]["why"] != "ended: You started this task" {
		t.Fatalf("for you listed %v", got)
	}
	if all := listAs(t, ""); len(all) != 2 || all[0]["why"] != nil {
		t.Fatalf("the plain list is narrowed or carries a reason: %v", all)
	}
}
