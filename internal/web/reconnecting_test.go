package web

import (
	"context"
	"encoding/json"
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
	if got := string(b); !strings.Contains(got, `"ended":"the agent's terminal cannot be reached"`) || strings.Contains(got, "reconnecting") {
		t.Errorf("the terminal said %s", got)
	}
}
