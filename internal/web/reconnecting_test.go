package web

import (
	"context"
	"encoding/json"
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

// noShells is a runner no Box shell reaches in these tests: the link is not here to ask.
type noShells struct{}

func (noShells) BoxShell(context.Context, domain.TaskID, domain.BoxName, wire.Size) (io.ReadWriteCloser, error) {
	return nil, domain.ErrLinkMoving
}

// movingTerms is a running task's session whose machine's link no replica holds fresh, or that another replica holds
// at holder.
type movingTerms struct {
	sessionless
	holder string
}

func (m movingTerms) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	if m.holder == "" {
		return "", false, domain.ErrLinkMoving
	}
	return m.holder, false, nil
}

// firstNotice dials path on a portal for a running task and reads the first text message.
func firstNotice(t *testing.T, terms Terminals, path string) map[string]any {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Terms: terms, Shells: noShells{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"Mia"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var n map[string]any
	if err := json.Unmarshal(b, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

// While a deploy moves the machine's link, the agent's session is fine: the terminal says it is reconnecting, not that
// the task has no live session.
func TestATerminalWhoseMachineIsNotLinkedFreshSaysItIsReconnecting(t *testing.T) {
	n := firstNotice(t, movingTerms{}, "/api/tasks/7/terminal")
	if n["reconnecting"] != true || n["ended"] != nil {
		t.Errorf("the terminal said %v", n)
	}
}

func TestATerminalWhoseHolderReplicaIsGoneSaysItIsReconnecting(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	n := firstNotice(t, movingTerms{holder: gone.URL}, "/api/tasks/7/terminal")
	if n["reconnecting"] != true || n["ended"] != nil {
		t.Errorf("the terminal said %v", n)
	}
}

func TestABoxShellWhoseMachineIsNotLinkedFreshSaysItIsReconnecting(t *testing.T) {
	n := firstNotice(t, movingTerms{}, "/api/tasks/7/box-shell")
	if n["reconnecting"] != true || n["ended"] != nil {
		t.Errorf("the Box shell said %v", n)
	}
}

func TestATerminalOfAFailedTaskStillEndsWithItsState(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{domain.ErrNoSession}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Failed}}})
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
	if got := string(b); !strings.Contains(got, `"ended":"the agent's terminal has ended"`) || strings.Contains(got, "reconnecting") {
		t.Errorf("the terminal said %s", got)
	}
}

// Each strip says why it is not connected by the task's state: not started while it is queued or starting, ended once
// the agent is past its turns, and unreachable while it runs. A Box shell the runner refuses says the runner's reason.
func TestEachStripSaysWhyItIsNotConnectedByTheTasksState(t *testing.T) {
	noLaunch := fmt.Errorf("box shell of 7: %w: %w", domain.ErrNoSession, &wire.Error{Code: wire.CodeRefused, Msg: wire.NoLaunch})
	stopped := fmt.Errorf("box shell of 7: %w: %w", domain.ErrNoSession, &wire.Error{Code: wire.CodeRefused, Msg: "Box main is stopped"})
	for _, c := range []struct {
		state domain.State
		agent any
		box   any
		err   error
	}{
		{domain.Queued, termEnded{Ended: agentNotYet}, termEnded{Ended: boxNotYet, NotYet: true}, domain.ErrNoSession},
		{domain.Starting, termEnded{Ended: agentNotYet}, termEnded{Ended: boxNotYet, NotYet: true}, noLaunch},
		{domain.Running, termEnded{Ended: agentUnreachable}, termEnded{Ended: boxUnreachable}, noLaunch},
		{domain.Waiting, termEnded{Ended: agentUnreachable}, termEnded{Ended: boxUnreachable}, domain.ErrNoSession},
		{domain.Delivering, termEnded{Ended: agentEnded}, termEnded{Ended: boxUnreachable}, domain.ErrNoSession},
		{domain.Done, termEnded{Ended: agentEnded}, termEnded{Ended: boxUnreachable}, noLaunch},
		{domain.Running, termEnded{Ended: agentUnreachable}, termEnded{Ended: "Box main is stopped"}, stopped},
		{domain.Running, termReconnecting{Reconnecting: true}, termReconnecting{Reconnecting: true}, domain.ErrLinkMoving},
	} {
		if got := agentNotice(c.state, true, c.err); got != c.agent {
			t.Errorf("the agent strip of a %s task with %v said %+v, want %+v", c.state, c.err, got, c.agent)
		}
		if got := shellNotice(c.state, true, c.err); got != c.box {
			t.Errorf("the Box strip of a %s task with %v said %+v, want %+v", c.state, c.err, got, c.box)
		}
	}
	if got := agentNotice(domain.Queued, false, domain.ErrNoSession); got != (termEnded{Ended: agentUnreachable}) {
		t.Errorf("a task that could not be read said %+v", got)
	}
}
