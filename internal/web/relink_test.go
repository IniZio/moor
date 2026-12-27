package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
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

// stoppingServer is a portal replica whose Box starts meet an update, the first fail ones and then each one when fail
// is negative, that begins to stop when stopping closes.
func stoppingServer(t *testing.T, b Boxes, stopping <-chan struct{}) http.Handler {
	t.Helper()
	cfg := Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxWait: time.Minute, Stopping: stopping}
	h, err := New(cfg, Deps{
		Boxes: b, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// firstStart is Boxes that tell when the first Box start reaches them, which is when a call is waiting.
type firstStart struct {
	*fakeBoxes
	arrived chan struct{}
	once    sync.Once
}

func (f *firstStart) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error) {
	f.once.Do(func() { close(f.arrived) })
	return f.fakeBoxes.EnsureBox(ctx, id, name, fresh, reason)
}

// stopOnFirstStart closes stopping once the first Box start reaches b, and gives how long ago it did, so a test times
// the answer from the stop and not from the connections made before the call waited.
func stopOnFirstStart(b *firstStart, stopping chan struct{}) (since func() time.Duration) {
	var at atomic.Int64
	go func() {
		<-b.arrived
		at.Store(time.Now().UnixNano())
		close(stopping)
	}()
	return func() time.Duration { return time.Since(time.Unix(0, at.Load())) }
}

// A Box start that waits for an update on a replica that begins to stop answers within the replica's last second, as
// any Box wait does then, and one on a replica that stays waits for the link.
func TestABoxStartThatWaitsOutAnUpdateAnswersWhenItsReplicaBeginsToStop(t *testing.T) {
	const answersWithin = 500 * time.Millisecond
	t.Run("box_start", func(t *testing.T) {
		stopping := make(chan struct{})
		b := &firstStart{fakeBoxes: &fakeBoxes{err: errRestarting}, arrived: make(chan struct{})}
		srv := timedServer(t, stoppingServer(t, b, stopping))
		since := stopOnFirstStart(b, stopping)
		text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "main"})
		if took := since(); isErr || took > answersWithin ||
			text != "main is still starting: its setup goes on. Call box_start with the name main again to wait for it.\n" {
			t.Fatalf("after %s: error %v, text %q", took, isErr, text)
		}
	})
	t.Run("desk route", func(t *testing.T) {
		stopping := make(chan struct{})
		b := &firstStart{fakeBoxes: &fakeBoxes{token: "task.ok", err: errRestarting}, arrived: make(chan struct{})}
		h := stoppingServer(t, b, stopping)
		since := stopOnFirstStart(b, stopping)
		w := askBox(h, "/internal/tasks/7/box", "task.ok")
		if took := since(); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "reconnecting") ||
			took > answersWithin {
			t.Fatalf("after %s: got %d %s", took, w.Code, w.Body.String())
		}
	})
	t.Run("replica stays", func(t *testing.T) {
		b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Box: wire.BoxStarted}, errs: []error{errRestarting, errRestarting}}
		w := askBox(stoppingServer(t, b, make(chan struct{})), "/internal/tasks/7/box", "task.ok")
		if w.Code != http.StatusOK || len(b.asked) != 3 {
			t.Fatalf("got %d %s after %d starts, want the Box on the third", w.Code, w.Body.String(), len(b.asked))
		}
	})
}
