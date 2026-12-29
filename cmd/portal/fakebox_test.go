package main

import (
	"context"
	"errors"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// upNamed brings up a named Box of the launch held already holds, and says whether b asked for one. h.mu is held.
func (h *fakeHost) upNamed(same bool, held runner.Held, b runner.Box) bool {
	if !same || b.Name == "" || b.Name == domain.MainBox {
		return false
	}
	h.tasks[b.Fence.Task] = withNamedBox(held, b.Name)
	return true
}

// withNamedBox is held with Box name running in a part of its own, as Docker's Up of a named Box leaves the task's
// other parts as they are.
func withNamedBox(held runner.Held, name domain.BoxName) runner.Held {
	held.Parts = append(slices.DeleteFunc(slices.Clone(held.Parts), func(p runner.Part) bool { return p.Name == name.Part() }),
		runner.Part{Name: name.Part(), Container: held.Fence.Task + "-" + name.Part(), State: "running"})
	return held
}

// StopBox and StartBox flip the Box part's state, keeping the task listed, as Docker's stop and start do. A named
// Box comes up with the part of its own name.
func (h *fakeHost) StopBox(_ context.Context, f wire.Fence, name domain.BoxName) error {
	_, err := h.setBox(f.Task, name.Part(), "exited")
	return err
}

func (h *fakeHost) StartBox(_ context.Context, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost, _ func(phase, detail string)) (domain.BoxStart, error) {
	if h.partState(f.Task, name.Part()) == "paused" {
		_, err := h.setBox(f.Task, name.Part(), "running")
		return domain.BoxWokeFromSleep, err
	}
	started, err := h.setBox(f.Task, name.Part(), "running")
	if started {
		h.mu.Lock()
		h.hosts = append(h.hosts, hosts)
		h.mu.Unlock()
		return domain.BoxStartedFromStop, err
	}
	return domain.BoxWasRunning, err
}

// SleepBox pauses the Box part, as Docker does.
func (h *fakeHost) SleepBox(_ context.Context, f wire.Fence, name domain.BoxName) (runner.Slept, error) {
	_, err := h.setBox(f.Task, name.Part(), "paused")
	return runner.Slept{}, err
}

func (h *fakeHost) partState(task, part string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.tasks[task].Parts {
		if p.Name == part {
			return p.State
		}
	}
	return ""
}

func (h *fakeHost) setBox(task, part, state string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held, ok := h.tasks[task]
	if !ok {
		return false, errors.New("fake host: no such task")
	}
	// A listing handed out earlier still reads the old parts, so the new state goes in a copy.
	held.Parts = slices.Clone(held.Parts)
	h.tasks[held.Fence.Task] = held
	for i, p := range held.Parts {
		if p.Name == part && p.State != state {
			held.Parts[i].State = state
			return true, nil
		}
	}
	return false, nil
}
