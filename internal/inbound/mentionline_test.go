package inbound_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

// A mention that reopens an ended task shows the task's thread line once its transaction committed, with the task as
// saved: the task service of the transaction runs no watcher, so the route keeps the change and shows it.
func TestAMentionThatChangesATasksLineShowsItOnceCommitted(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	var shown []domain.Task
	w.svc = inbound.New(inbound.Deps{
		Store: w, Numbers: w, Specs: w, Allowed: w, Branches: w, Pulls: w, People: w, Comments: w, Threads: w, Clock: w.clock, Config: mentionCfg, Hands: w,
		Line: func(_ context.Context, t domain.Task) { shown = append(shown, t) },
	})
	w.released("t1")
	w.running("t2")
	w.pulls[90] = "t1"
	w.receive(mention("d1", 7, "add a test for the export"))
	if len(shown) != 1 || shown[0].ID != "t1" || shown[0].State != domain.Queued {
		t.Fatalf("shown %+v, want t1 once, queued as the mention left it", shown)
	}
	w.pulls[91] = "t2"
	two := mention("d2", 8, "and the header")
	two.Comment.Number = 91
	w.receive(two)
	if len(shown) != 1 {
		t.Errorf("shown %d tasks after a mention that left a running task's line as it was, want still 1", len(shown))
	}
	w.receive(mention("d1", 7, "add a test for the export"))
	if len(shown) != 1 {
		t.Errorf("shown %d tasks after a redelivery, want still 1", len(shown))
	}
}
