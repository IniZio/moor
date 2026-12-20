package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// steps records, in order, what a steer did to the task's state and its session.
type steps struct {
	mu  sync.Mutex
	did []string
}

func (s *steps) add(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.did = append(s.did, step)
}

type wakingTerms struct{ s *steps }

func (wakingTerms) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (wakingTerms) TermAttach(context.Context, domain.TaskID, wire.TermAttach) (io.ReadWriteCloser, error) {
	return nil, domain.ErrNoSession
}

func (wakingTerms) Screen(context.Context, domain.TaskID, int) (string, error) { return "", nil }

func (wakingTerms) ToolsListed(context.Context, domain.TaskID, string) error { return nil }

func (t wakingTerms) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	t.s.add("type " + text)
	return "", nil
}

func (t wakingTerms) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	return t.Type(ctx, id, text, line)
}

type recordedSteer struct {
	TaskActions
	s *steps
}

func (a recordedSteer) Steer(context.Context, domain.TaskID) (task.Outcome, error) {
	a.s.add("reopen")
	return task.Outcome{}, nil
}

func steerDone(t *testing.T) []string {
	t.Helper()
	s := &steps{}
	done := domain.Task{ID: "7", State: domain.Done}
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: wakingTerms{s}, Act: recordedSteer{s: s}, Tasks: oneTask{t: done}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/tasks/7/input", strings.NewReader(`{"text":"go on"}`))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("input answered %d %q", w.Code, w.Body.String())
	}
	return s.did
}

func TestASteerReopensTheTaskAndTypesWithoutStartingTheBox(t *testing.T) {
	got := steerDone(t)
	want := []string{"reopen", "type go on"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("a steer of a done task did\n%q\nwant\n%q", got, want)
	}
}
