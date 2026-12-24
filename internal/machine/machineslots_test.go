package machine

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// slotsLink is a runner that says it has slots.
type slotsLink struct {
	protoLink
	slots int
}

func (l *slotsLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if r, ok := out.(*wire.RunnerStatusReply); ok {
		r.Slots = l.slots
	}
	return l.protoLink.Open(ctx, op, body, out)
}

func TestALinkWritesTheSlotsItsRunnerSaysToItsMachinesRow(t *testing.T) {
	store := &lostStore{}
	c := NewControl(ControlConfig{Store: store, Clock: tasktest.NewClock(offeredAt), Tick: time.Hour, Log: slog.New(slog.DiscardHandler)})
	if err := c.Serve(t.Context(), Peer{ID: "r1", Gen: 1}, &slotsLink{protoLink: protoLink{proto: wire.ProtoPrefetch}, slots: 3}); err != nil {
		t.Fatal(err)
	}
	if store.slots != 3 {
		t.Fatalf("the row says %d slots after a link of a runner with 3, want 3", store.slots)
	}
}
