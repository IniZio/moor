package web

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// afterBoxes answers every start with reply once done closes, keeping no record: a call the client cancelled may still
// be held on the server's side when the answer comes.
type afterBoxes struct {
	*fakeBoxes
	done  chan struct{}
	reply wire.BoxAnswer
}

func (b afterBoxes) EnsureBox(ctx context.Context, _ domain.TaskID, name domain.BoxName, _ bool, _ string) (wire.BoxAnswer, error) {
	select {
	case <-b.done:
		return b.reply, nil
	case <-ctx.Done():
		return wire.BoxAnswer{}, fmt.Errorf("box %s: still starting: %w", name, ctx.Err())
	}
}

func boxStartCall() *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: "box_start", Arguments: map[string]any{"name": "main"}}
}

// A desk's client may cancel each call at its own limit, short of the server's wait. The call after the setup ended
// is told how it went, though the Box already runs.
func TestACallCancelledMidWaitIsFollowedByAnAnswerThatTellsHowTheSetupWent(t *testing.T) {
	worked := wire.BoxSetup{Took: 12*time.Minute + 56*time.Second}
	failed := wire.BoxSetup{Took: time.Minute, Failed: "make setup\nE: no package left-pad"}
	checkSetupAnswer(t, worked, "main already running, /workspace\nIts setup worked, it took 12m56s.\n", false)
	checkSetupAnswer(t, failed, "main runs, but its setup failed, its last lines:\nmake setup\nE: no package left-pad\n", true)
}

func checkSetupAnswer(t *testing.T, setup wire.BoxSetup, want string, wantErr bool) {
	t.Helper()
	b := afterBoxes{&fakeBoxes{}, make(chan struct{}), wire.BoxAnswer{Box: wire.BoxRunning, Tree: "/workspace", Setup: &setup}}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxWait: time.Minute}, Deps{
		Boxes: b, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := desk(t, timedServer(t, h), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		_, err := cs.CallTool(ctx, boxStartCall())
		cancel()
		if err == nil {
			t.Fatal("a call the client cancelled got an answer")
		}
	}
	close(b.done)
	if text, isErr := textOf(t, cs, boxStartCall()); text != want || isErr != wantErr {
		t.Errorf("error %v, text %q, want error %v, text %q", isErr, text, wantErr, want)
	}
}
