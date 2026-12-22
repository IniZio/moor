package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// relinkTerms names where the link is on each look: a holder URL, "" for here, or "-" for no link at all.
type relinkTerms struct {
	sessionless
	mu    sync.Mutex
	looks []string
}

func (t *relinkTerms) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.looks[0]
	if len(t.looks) > 1 {
		t.looks = t.looks[1:]
	}
	if at == "-" {
		return "", false, domain.ErrNoSession
	}
	return at, at == "", nil
}

func relinkServer(t *testing.T, b Boxes, wait time.Duration, looks ...string) http.Handler {
	t.Helper()
	cfg := Config{UserHeader: "X-User", InternalSecret: "s3cret", RelinkWait: wait}
	h, err := New(cfg, Deps{Boxes: b, Terms: &relinkTerms{looks: looks}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestABoxAskedWhileTheRunnerRedialsWaitsForItsLink(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Box: wire.BoxStarted}}
	w := askBox(relinkServer(t, b, 10*time.Second, "-", "-", ""), "/internal/tasks/7/box", "task.ok")
	if w.Code != http.StatusOK || len(b.asked) != 1 {
		t.Fatalf("got %d %s after %d starts", w.Code, w.Body.String(), len(b.asked))
	}
}

func TestABoxAskedWhileTheLinkMovesBetweenReplicasFollowsItToTheNewOne(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	newer := &fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted}}
	newSrv := httptest.NewServer(relinkServer(t, newer, time.Second, ""))
	defer newSrv.Close()
	older := &fakeBoxes{}
	oldSrv := httptest.NewServer(relinkServer(t, older, time.Second, newSrv.URL))
	defer oldSrv.Close()
	near := &fakeBoxes{token: "task.ok"}
	w := askBox(relinkServer(t, near, 10*time.Second, oldSrv.URL, gone.URL, newSrv.URL), "/internal/tasks/7/box", "task.ok")
	if w.Code != http.StatusOK || len(newer.asked) != 1 || len(older.asked)+len(near.asked) != 0 {
		t.Fatalf("got %d %s; starts new %d, old %d, near %d", w.Code, w.Body.String(), len(newer.asked), len(older.asked), len(near.asked))
	}
}

func TestABoxAskedWhenTheRunnerStaysAwaySaysItIsReconnecting(t *testing.T) {
	b := &fakeBoxes{token: "task.ok"}
	w := askBox(relinkServer(t, b, 300*time.Millisecond, "-"), "/internal/tasks/7/box", "task.ok")
	body := w.Body.String()
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(body, "reconnecting") || strings.Contains(body, "no live session") || len(b.asked) != 0 {
		t.Fatalf("got %d %s", w.Code, body)
	}
}

// errRestarting is how a Box start comes back from a machine that restarts for an update while it starts.
var errRestarting = fmt.Errorf("box of 7: %w: box.start: busy: this machine is restarting for an update", domain.ErrLinkMoving)

func TestABoxStartThatMeetsAnUpdateIsAskedAgainOnceTheLinkIsBack(t *testing.T) {
	for _, path := range []string{"/internal/tasks/7/box", "/internal/tasks/7/boxes/web"} {
		b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Box: wire.BoxStarted}, errs: []error{errRestarting, errRestarting}}
		w := askBox(relinkServer(t, b, 10*time.Second, ""), path, "task.ok")
		if w.Code != http.StatusOK || len(b.asked) != 3 {
			t.Fatalf("%s: got %d %s after %d starts, want the Box on the third", path, w.Code, w.Body.String(), len(b.asked))
		}
	}
}

func TestABoxStartThatMeetsAnUpdatePastTheBoundSaysTheRunnerIsReconnecting(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", err: errRestarting}
	const bound = 300 * time.Millisecond
	began := time.Now()
	w := askBox(relinkServer(t, b, bound, ""), "/internal/tasks/7/box", "task.ok")
	took, body := time.Since(began), w.Body.String()
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(body, "reconnecting") || strings.Contains(body, "did not answer") {
		t.Fatalf("got %d %s", w.Code, body)
	}
	if took < bound || took > bound+2*relinkPoll+time.Second || len(b.asked) < 2 {
		t.Fatalf("answered after %s and %d starts, want past the bound of %s with the start asked again", took, len(b.asked), bound)
	}
}
