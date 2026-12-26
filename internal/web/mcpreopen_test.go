package web

import (
	"context"
	"fmt"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// reopeningSteer reopens a done task as the task service does one whose containers are gone, or refuses it as one
// whose starter has no agent key now when keyGone names them.
type reopeningSteer struct {
	liveSteer
	keyGone domain.Person
}

func (r reopeningSteer) Reopen(ctx context.Context, id domain.TaskID, _ domain.MessageData) (task.Outcome, error) {
	t, err := fakeTasks{g: r.g}.Load(ctx, id)
	switch {
	case err != nil:
		return task.Outcome{}, err
	case r.keyGone != "":
		return task.Outcome{Task: t}, &domain.KeyGoneError{Holder: r.keyGone}
	case t.State != domain.Done:
		return task.Outcome{Task: t}, fmt.Errorf("task %s: %w", id, domain.ErrRefused)
	}
	r.g.setState(id, domain.Queued)
	t.State = domain.Queued
	return task.Outcome{Task: t}, nil
}

func TestTaskSteerToADoneTaskWhoseContainersAreGoneStartsItAgain(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.setState("11", domain.Done)
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.Act = reopeningSteer{liveSteer: liveSteer{g: g}} })
	text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "also add a test"})
	if want := "Sent. Task #11 starts again; the agent reads the conversation so far, then your line.\n"; isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
	if got, _ := (fakeTasks{g: g}).Load(context.Background(), "11"); got.State != domain.Queued || len(g.kb.typed()) != 0 {
		t.Errorf("the task is %s and %q was typed, want it queued with nothing typed", got.State, g.kb.typed())
	}
}

func TestTaskSteerToADoneTaskWhoseStarterHasNoAgentKeyNowIsRefused(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.setState("11", domain.Done)
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.Act = reopeningSteer{liveSteer: liveSteer{g: g}, keyGone: "Lee"} })
	text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "go on"})
	if want := "Not sent: Lee has no agent key now. Re-run to use yours.\n"; !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
}
