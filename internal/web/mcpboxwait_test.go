package web

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldBoxes is a start that runs on until done closes, which a caller stops waiting for as the machine's does.
type heldBoxes struct {
	*fakeBoxes
	done chan struct{}
}

func (b heldBoxes) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error) {
	select {
	case <-b.done:
		return b.fakeBoxes.EnsureBox(ctx, id, name, fresh, reason)
	case <-ctx.Done():
		return wire.BoxAnswer{}, fmt.Errorf("box %s of %s: still starting: %w", name, id, ctx.Err())
	}
}

// A desk gives up on a call it hears nothing of for a while, whatever the progress a hop between drops, so a setup
// longer than that answers before it and the next box_start waits on.
func TestASetupThatOutlastsTheCallAnswersThatItGoesOnAndTheNextCallWaitsForIt(t *testing.T) {
	b := heldBoxes{&fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted}}, make(chan struct{})}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxWait: 50 * time.Millisecond}, Deps{
		Boxes: b, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "main"})
	if isErr || text != "main is still starting: its setup goes on. Call box_start with the name main again to wait for it.\n" {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	close(b.done)
	if text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "main"}); isErr || !strings.HasPrefix(text, "main ready in ") {
		t.Errorf("the next call: error %v, text %q", isErr, text)
	}
}

// A replica that begins to stop answers a box_start that waits on a setup as one that outlasted the call, so the desk
// asks again through a replica that stays.
func TestASetupWaitOnAReplicaThatStopsAnswersThatItGoesOn(t *testing.T) {
	b := heldBoxes{&fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted}}, make(chan struct{})}
	stopping := make(chan struct{})
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxWait: time.Minute, Stopping: stopping}, Deps{
		Boxes: b, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	close(stopping)
	text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "main"})
	if isErr || text != "main is still starting: its setup goes on. Call box_start with the name main again to wait for it.\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
}
