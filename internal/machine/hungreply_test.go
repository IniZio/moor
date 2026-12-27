package machine

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// heardStore counts the ticks that recorded the runner as heard, and holds no tasks.
type heardStore struct {
	Store
	mu    sync.Mutex
	heard int
}

func (s *heardStore) Heard(context.Context, domain.RunnerID, int64, time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard++
	return true, nil
}

func (s *heardStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heard
}

func (*heardStore) NoteLayout(context.Context, domain.RunnerID, domain.MachineLayout) (bool, error) {
	return false, nil
}

func (*heardStore) NoteSlots(context.Context, domain.RunnerID, int) error { return nil }

func (*heardStore) NoteRoom(context.Context, domain.RunnerID, int64, *domain.Room) (bool, error) {
	return true, nil
}

func (*heardStore) TasksOn(context.Context, domain.RunnerID) ([]domain.Task, error) { return nil, nil }

func (*heardStore) TasksToType(context.Context, domain.RunnerID, time.Time, int) ([]domain.Task, error) {
	return nil, nil
}

func (*heardStore) Machine(_ context.Context, id domain.RunnerID) (domain.Machine, error) {
	return domain.Machine{ID: id}, nil
}

// hungLink is a runner that answers its status and never answers task.list, as one whose docker CLI call hangs. Like the
// real link, a call it holds ends when its context does.
type hungLink struct{}

func (hungLink) Open(ctx context.Context, op wire.Kind, _, _ any) (Stream, error) {
	if op == wire.KindRunnerStatus {
		return nopStream{}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err() //nolint:wrapcheck // a test double
}

func (hungLink) Done() <-chan struct{} { return nil }
func (hungLink) Close() error          { return nil }

// syncBuffer is a log sink the link's goroutines may write at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p) //nolint:wrapcheck // a test double
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestARunnerThatNeverAnswersTaskListStaysHeardAndTheHungCallIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &heardStore{}
		var logs syncBuffer
		clock := tasktest.NewClock(time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC))
		c := NewControl(ControlConfig{Store: store, Clock: clock, Log: slog.New(slog.NewTextHandler(&logs, nil))})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- c.Serve(ctx, Peer{ID: "r1", Gen: 1}, hungLink{}) }()
		time.Sleep(5 * time.Minute)
		heard, logged := store.count(), logs.String()
		cancel()
		<-done
		if heard < 3 {
			t.Errorf("the runner was heard on %d ticks in five minutes of a hung task.list, want every tick after the hung call ends", heard)
		}
		if !strings.Contains(logged, "task.list") {
			t.Errorf("no log names the hung op task.list; the log:\n%s", logged)
		}
	})
}
