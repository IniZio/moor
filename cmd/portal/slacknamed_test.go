package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The thread's status says the task its agent named while it is open, the newest first, and says Done with the line it
// delivered and where it is once the agent finishes it. A thread with no named task reads as it did.
func TestAThreadsStatusShowsTheNamedTaskAndDoneWhenItIs(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	ctx := context.Background()
	titled := func(title string) string {
		return strings.Replace(statusWith("Running", w.id), "Fix the login copy", title, 1)
	}
	name := func(title string) func() (domain.NamedTask, error) {
		return func() (domain.NamedTask, error) { return w.p.tasks.NameTask(ctx, w.id, 0, title, "") }
	}
	finish := func(number int, result, output string) func() (domain.NamedTask, error) {
		return func() (domain.NamedTask, error) { return w.p.tasks.FinishNamedTask(ctx, w.id, number, result, output) }
	}
	if got, want := w.lineOf(), statusWith("Running", w.id); got != want {
		t.Fatalf("no named task: %q, want %q", got, want)
	}
	const pull = "https://github.com/acme/shop-web/pull/9"
	done := strings.Replace(titled("Fix the footer"), " · Running", " · Done: footer is sticky · <"+pull+"|Output> · Running", 1)
	steps := []struct {
		name string
		do   func() (domain.NamedTask, error)
		want string
	}{
		{"a task is named", name("Fix the footer"), titled("Fix the footer")},
		{"a second is named", name("Tidy the header"), titled("Tidy the header")},
		{"the newest is done", finish(2, "header tidied", ""), titled("Fix the footer")},
		{"the last open one is done", finish(1, "footer is sticky", pull), done},
	}
	for _, s := range steps {
		w.clock.Advance(time.Minute)
		if _, err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got := w.lineOf(); got != s.want || w.posts() != 1 {
			t.Errorf("%s: status %q after %d posts, want %q", s.name, got, w.posts(), s.want)
		}
	}
}
