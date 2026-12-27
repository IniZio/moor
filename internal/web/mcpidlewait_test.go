package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// The wait of a thread's task a message woke after it gave up its slot says a message woke it, not that a question was
// answered.
func TestTheSlotWaitOfAWokenThreadsTaskSaysAMessageWokeIt(t *testing.T) {
	ctx := context.Background()
	clock := tasktest.NewClock(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))
	svc := task.New(tasktest.NewMemory(), clock, task.Config{TimeLimit: 48 * time.Hour})
	in := task.StartInput{ID: "11", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann", InThread: true}
	if _, err := svc.StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1}, {Kind: task.TurnEnded, Run: 1, Turn: 1}} {
		if _, err := svc.Report(ctx, "11", r); err != nil {
			t.Fatal(err)
		}
	}
	clock.Advance(domain.ParkAfter)
	if _, err := svc.TimeLimit(ctx, "11"); err != nil {
		t.Fatal(err)
	}
	said := domain.MessageData{Role: domain.RolePerson, By: "mei", Text: "and the header", Source: domain.SourceTyped, ID: "line-1", Held: domain.HeldScreen}
	out, err := svc.Hear(ctx, "11", said)
	if err != nil {
		t.Fatal(err)
	}
	if v := slotWait(out.Task); v == nil || strings.Contains(v.Text, "question") || !strings.Contains(v.Text, "message") {
		t.Errorf("slot wait of %s awaits %q = %+v, want it to say a message woke the task", out.Task.State, out.Task.Awaits, v)
	}
}

// A person's task_wait on a thread's task that idles answers at once with the task as task_read gives it, whether the
// task still holds its slot or parked: nothing moves the task again until someone writes to it.
func TestTaskWaitAnswersAtOnceOnAnIdleThreadsTask(t *testing.T) {
	for _, awaits := range []domain.Awaits{domain.AwaitsIdle, domain.AwaitsIdleParked} {
		g, srv, reads := waitRig(t, awaits, func(c *Config, _ *Deps) { c.BoxWait = time.Minute })
		answer := startWait(t, srv, map[string]any{"task": "11"})
		stillWaiting(t, reads, answer, 3)
		g.setState("11", domain.Waiting)
		if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 waiting\n") {
			t.Errorf("%s: %q, want the idle task read at once", awaits, text)
		}
	}
}
