package web

import (
	"context"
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
