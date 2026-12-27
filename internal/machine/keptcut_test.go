package machine

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// keptWithALineOwed is a done task t1 on a runner with a mention a replica left held, whose keep window is a day.
func keptWithALineOwed(t *testing.T) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.proto = wire.Proto
	k.taskOn("t1")
	c := domain.Comment{ID: 7, Author: "kai", Surface: "GitHub", Text: "add a test", URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-7"}
	d := c.Heard("github")
	d.Held = domain.HeldScreen
	if _, err := k.svc.RecordMessage(context.Background(), "t1", d); err != nil {
		t.Fatal(err)
	}
	k.end("t1")
	return k
}

// A done task keeps its session for a day, and for 30 minutes once a newer run of the same work started. The sweep sends
// the line owed to it while the desk is there, and stops once the newer run cut the keep and the runner removed the desk.
func TestTheSweepStopsSendingALineOwedToAKeptDoneTaskOnceANewerRunCutItsKeep(t *testing.T) {
	k := keptWithALineOwed(t)
	ctx := context.Background()
	k.clock.Advance(time.Hour)
	k.h.handOwed(ctx, k.load("t1"))
	if len(k.link.sends) != 1 {
		t.Fatalf("an hour after the end, inside the day, the line was sent %d times, want once", len(k.link.sends))
	}
	k.taskOn("t2")
	k.h.handOwed(ctx, k.load("t1"))
	if len(k.link.sends) != 1 {
		t.Errorf("with a newer run after the cut, the line was sent %d times, want no more", len(k.link.sends))
	}
}
