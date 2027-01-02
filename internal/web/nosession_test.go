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

	"github.com/IniZio/moor/internal/conversation"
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

func (s sessionless) Type(context.Context, domain.TaskID, string, string) (string, error) {
	return "", s.err
}

func (s sessionless) TypeHeld(context.Context, domain.TaskID, string, string) (string, error) {
	return "", s.err
}

func (s sessionless) ToolsListed(context.Context, domain.TaskID, string) error { return s.err }

type oneTask struct {
	TaskReader
	t    domain.Task
	rows []domain.EventRow
}

func (o oneTask) EventsAfter(context.Context, domain.TaskID, int64, int) ([]domain.EventRow, error) {
	return o.rows, nil
}

func (o oneTask) Load(context.Context, domain.TaskID) (domain.Task, error) { return o.t, nil }

// A refused steer and a missing session are told by the task's state: a task that has not begun, or has finished its
// session, has no live session now; an ended one can be run again.
func TestTheSentenceForATaskWithNoTypeableSessionFollowsItsState(t *testing.T) {
	const refused = "This task can no longer be typed to. Re-run to continue."
	const reconnecting = conversation.RunnerReconnecting
	for _, c := range []struct {
		state     domain.State
		refused   string
		noSession string
	}{
		{domain.Queued, "The task has no live session. It is queued.", "The task has no live session. It is queued."},
		{domain.Starting, "The task has no live session. It is starting.", "The task has no live session. It is starting."},
		{domain.Running, refused, reconnecting},
		{domain.Waiting, refused, reconnecting},
		{domain.Delivering, "The task has no live session. It is delivering.", "The task has no live session. It is delivering."},
		{domain.Done, refused, "The task has no live session. It is done. Re-run to continue."},
		{domain.Failed, refused, "The task has no live session. It is failed. Re-run to continue."},
		{domain.Unanswered, refused, "The task has no live session. It is unanswered. Re-run to continue."},
		{domain.Superseded, refused, "The task has no live session. It is superseded. Re-run to continue."},
		{domain.Cancelled, refused, "The task has no live session. It is cancelled. Re-run to continue."},
	} {
		s := &server{deps: Deps{Tasks: oneTask{t: domain.Task{ID: "7", State: c.state}}}}
		if status, got := s.termProblem(context.Background(), "7", fmt.Errorf("steer 7: %w", domain.ErrRefused)); status != http.StatusConflict || got != c.refused {
			t.Errorf("a steer of a %s task: %d %q, want %q", c.state, status, got, c.refused)
		}
		if status, got := s.termProblem(context.Background(), "7", fmt.Errorf("terminal of 7: %w", domain.ErrNoSession)); status != http.StatusConflict || got != c.noSession {
			t.Errorf("a %s task with no session: %d %q, want %q", c.state, status, got, c.noSession)
		}
	}
}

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
	if n.Ended != agentEnded {
		t.Errorf("the terminal said %+v", n)
	}
}

// exited is a session whose terminal exits at once.
type exited struct{ sessionless }

func (exited) TermAttach(context.Context, domain.TaskID, wire.TermAttach) (io.ReadWriteCloser, error) {
	r, w := io.Pipe()
	go func() { _ = wire.WriteTerm(w, wire.TermExit, nil); _ = w.Close() }()
	return struct {
		io.Reader
		io.Writer
		io.Closer
	}{r, io.Discard, r}, nil
}

func TestATerminalThatExitsSaysTheAgentsTerminalHasEnded(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: exited{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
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
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("no end notice: %v", err)
		}
		if typ != websocket.MessageText || strings.Contains(string(b), "seat") {
			continue
		}
		if got := string(b); !strings.Contains(got, `"ended":"the agent's terminal has ended"`) {
			t.Errorf("the terminal said %s", got)
		}
		return
	}
}
