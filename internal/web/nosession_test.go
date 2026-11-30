package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// sessionless reaches a runner that holds the task's desk and has no session behind it, as a task that failed
// before its session started does.
type sessionless struct{ err error }

func (sessionless) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (s sessionless) TermAttach(context.Context, domain.TaskID, wire.TermAttach) (io.ReadWriteCloser, error) {
	return nil, s.err
}

func (s sessionless) Screen(context.Context, domain.TaskID, int) (string, error) { return "", s.err }

func (s sessionless) Type(context.Context, domain.TaskID, string) error { return s.err }

func (sessionless) Wake(context.Context, domain.TaskID) (bool, func(), error) {
	return false, func() {}, nil
}

type oneTask struct {
	TaskReader
	t domain.Task
}

func (o oneTask) Load(context.Context, domain.TaskID) (domain.Task, error) { return o.t, nil }

func screenOf(t *testing.T, task domain.Task, err error) (int, string) {
	t.Helper()
	h, herr := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{err}, Tasks: oneTask{t: task}})
	if herr != nil {
		t.Fatal(herr)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/tasks/7/screen", nil)
	r.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestAFailedTaskWithoutASessionSaysSoWithItsStateAndReason(t *testing.T) {
	failed := domain.Task{ID: "7", State: domain.Failed, Failure: "the Box image was not found"}
	for name, err := range map[string]error{
		"the runner has no session": errors.New("runner: read the screen of 7: no such terminal"),
		"the task has no session":   fmt.Errorf("terminal of 7: %w", domain.ErrNoSession),
	} {
		code, body := screenOf(t, failed, err)
		for _, want := range []string{"no live session", "failed", "the Box image was not found"} {
			if code != http.StatusConflict || !strings.Contains(body, want) {
				t.Errorf("%s: got %d %q, want 409 with %q", name, code, body, want)
			}
		}
		if strings.Contains(body, "something went wrong") {
			t.Errorf("%s: the answer reads as a portal error: %q", name, body)
		}
	}
}

func TestARunningTaskWhoseSessionCannotBeReadStaysAPortalError(t *testing.T) {
	code, body := screenOf(t, domain.Task{ID: "7", State: domain.Running}, errors.New("runner: read the screen of 7: link reset"))
	if code != http.StatusInternalServerError || !strings.Contains(body, "something went wrong") {
		t.Errorf("got %d %q", code, body)
	}
}

func TestAFailedTasksTerminalEndsWithItsStateAndReason(t *testing.T) {
	failed := domain.Task{ID: "7", State: domain.Failed, Failure: "the Box image was not found"}
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{errors.New("runner: attach to the session of 7: no such terminal")}, Tasks: oneTask{t: failed}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/tasks/7/terminal", &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"Mia"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var n termEnded
	if err := json.Unmarshal(b, &n); err != nil {
		t.Fatal(err)
	}
	if n.Ended != "the task has no live session" || n.Detail != "It is failed: the Box image was not found." {
		t.Errorf("the terminal said %+v", n)
	}
}
