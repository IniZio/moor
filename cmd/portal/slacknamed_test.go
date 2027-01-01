package main

import (
	"context"
	"strings"
	"testing"
	"time"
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
	if got, want := w.lineOf(), statusWith("Running", w.id); got != want {
		t.Fatalf("no named task: %q, want %q", got, want)
	}
	steps := []struct {
		name string
		do   func() error
		want string
	}{
		{"a task is named", func() error { _, err := w.p.tasks.NameTask(ctx, w.id, 0, "Fix the footer", ""); return err }, titled("Fix the footer")},
		{"a second is named", func() error { _, err := w.p.tasks.NameTask(ctx, w.id, 0, "Tidy the header", ""); return err }, titled("Tidy the header")},
		{"the newest is done", func() error { _, err := w.p.tasks.FinishNamedTask(ctx, w.id, 2, "header tidied", ""); return err }, titled("Fix the footer")},
		{"the last open one is done", func() error {
			_, err := w.p.tasks.FinishNamedTask(ctx, w.id, 1, "footer is sticky", "https://github.com/acme/shop-web/pull/9")
			return err
		}, strings.Replace(titled("Fix the footer"), " · Running", " · Done: footer is sticky · <https://github.com/acme/shop-web/pull/9|Output> · Running", 1)},
	}
	for _, s := range steps {
		w.clock.Advance(time.Minute)
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got := w.lineOf(); got != s.want || w.posts() != 1 {
			t.Errorf("%s: status %q after %d posts, want %q", s.name, got, w.posts(), s.want)
		}
	}
}
