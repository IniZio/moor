package machine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func reviewRig(t *testing.T) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	t.Cleanup(k.h.c.hold(k.h))
	ctx := context.Background()
	in := task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", ReviewPrompt: "check it", By: "ann"}
	if _, err := k.svc.StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(ctx, "t1", r); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func (k *keepRig) session(state string, turn int64) {
	k.t.Helper()
	k.h.line(context.Background(), wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: state, Turn: turn})
	k.review()
}

func (k *keepRig) review() {
	k.t.Helper()
	if err := k.h.reviews(context.Background()); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) wantTyped(n int, when string) {
	k.t.Helper()
	if got := k.link.count(wire.KindTermSend); got != n {
		k.t.Fatalf("%s: the review prompt was typed %d times, want %d", when, got, n)
	}
}

func atReview(t *testing.T) *keepRig {
	t.Helper()
	k := reviewRig(t)
	k.session(wire.SessionWorking, 0)
	k.publish("t1")
	k.review()
	k.wantTyped(0, "while the turn that published still runs")
	k.session(wire.SessionDone, 1)
	k.wantTyped(1, "once that turn ended")
	return k
}

func TestAReviewPromptNoTurnTookIsTypedOnceMoreAndThenFailsTheTask(t *testing.T) {
	k := atReview(t)
	k.clock.Advance(10 * time.Second)
	k.review()
	k.wantTyped(1, "while the agent may still start")
	k.clock.Advance(time.Minute)
	k.review()
	k.review()
	k.wantTyped(2, "with no turn after a minute")
	k.clock.Advance(time.Minute)
	k.review()
	k.wantTyped(2, "with no turn after the second time")
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != "the agent did not take the review prompt: it was typed twice and no turn started" {
		t.Fatalf("the task is %s, failure %q", got.State, got.Failure)
	}
}

func TestAReviewPromptTheAgentTookIsNotTypedAgain(t *testing.T) {
	for name, lines := range map[string][]wire.TaskWatchLine{
		"a turn heard start and end": {{State: wire.SessionWorking, Turn: 1}, {State: wire.SessionDone, Turn: 2}},
		"only the turn's end heard":  {{State: wire.SessionDone, Turn: 2}},
		// Claude Code's turn that left shells running ends with the number of the turn after it.
		"a turn end with the old number": {{State: wire.SessionWorking, Turn: 0}, {State: wire.SessionDone, Turn: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			k := atReview(t)
			for _, l := range lines {
				k.session(l.State, l.Turn)
			}
			k.clock.Advance(10 * time.Minute)
			k.review()
			k.wantTyped(1, "after its turn")
			if got := k.load("t1"); got.State != domain.Done || got.Failure != "" {
				t.Fatalf("the task is %s, failure %q, want done on its first version", got.State, got.Failure)
			}
		})
	}
}

func TestAReviewPromptWaitsWhileTheAgentShowsADialog(t *testing.T) {
	k := atReview(t)
	k.session(wire.SessionBlocked, 1)
	k.clock.Advance(time.Hour / 4)
	k.review()
	k.session(wire.SessionDone, 1)
	k.wantTyped(1, "right after the dialog went")
	k.clock.Advance(time.Minute)
	k.review()
	k.wantTyped(2, "a minute after the dialog went")
}

func TestASessionThatTellsNoTurnsGetsItsReviewPromptAtOnceAndOnce(t *testing.T) {
	k := reviewRig(t)
	k.session("live", 0)
	k.publish("t1")
	k.review()
	k.wantTyped(1, "right after the publish")
	k.clock.Advance(10 * time.Minute)
	k.review()
	k.wantTyped(1, "ten minutes later")
	if got := k.load("t1").State; got != domain.Running || !slices.Contains(k.noteTexts("t1"), domain.PhaseReview) {
		t.Fatalf("the task is %s with notes %q", got, k.noteTexts("t1"))
	}
}
