package machine

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

type tasksOnStore struct{ lostStore }

func (*tasksOnStore) TasksOn(context.Context, domain.RunnerID) ([]domain.Task, error) {
	return []domain.Task{{ID: "t1"}, {ID: "t2"}}, nil
}

// A replica that takes up a machine's link names its live tasks once, so their screens' rows can be made true again.
func TestALinkTakenUpNamesItsMachinesLiveTasks(t *testing.T) {
	var mu sync.Mutex
	var told [][]domain.TaskID
	c := NewControl(ControlConfig{
		Store: &tasksOnStore{}, Clock: tasktest.NewClock(offeredAt), Tick: time.Hour, Log: slog.New(slog.DiscardHandler),
		TookUp: func(_ context.Context, ids []domain.TaskID) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, ids)
		},
	})
	if err := c.Serve(t.Context(), Peer{ID: "r1", Gen: 1}, &protoLink{proto: wire.ProtoPrefetch}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(told) != 1 || !slices.Equal(told[0], []domain.TaskID{"t1", "t2"}) {
		t.Fatalf("told %v, want once [t1 t2]", told)
	}
}
