package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// boxOps tells whether the runner stops and starts Boxes. One that does not leaves a done task's Box running.
func (h *holding) boxOps() bool { return h.proto >= wire.ProtoBox && !h.noBox.Load() }

func (h *holding) boxLock(id domain.TaskID) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.boxes == nil {
		h.boxes = map[domain.TaskID]*sync.Mutex{}
	}
	m := h.boxes[id]
	if m == nil {
		m = &sync.Mutex{}
		h.boxes[id] = m
	}
	return m
}

func boxRunning(lt wire.ListedTask) bool {
	return slices.ContainsFunc(lt.Parts, func(p wire.ListedPart) bool { return p.Name == "box" && p.State == "running" })
}

// stopBox stops the running Box of a done task the runner lists, so a kept task holds no memory. The task is read
// again under the Box lock: a steer that started the Box meanwhile has reopened it, and its Box stays up.
func (h *holding) stopBox(ctx context.Context, lt wire.ListedTask) error {
	if !h.boxOps() || !boxRunning(lt) {
		return nil
	}
	m := h.boxLock(domain.TaskID(lt.Task))
	if !m.TryLock() {
		return nil
	}
	defer m.Unlock()
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	if err != nil || t.State != domain.Done || t.Run != lt.Run {
		return nil //nolint:nilerr // the next tick reads it again
	}
	err = call(ctx, h.link, wire.KindBoxStop, wire.BoxStop{Fence: fenceOf(t)}, nil)
	if errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
		h.noBox.Store(true)
		h.log.Info("the runner does not stop Boxes, done tasks keep theirs running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("stop the Box of %s: %w", t.ID, err)
	}
	h.boxNote(ctx, t, domain.PhaseBoxStopped)
	h.log.Info("stopped the Box of a done task", "task", t.ID, "run", t.Run)
	return nil
}

func (h *holding) boxNote(ctx context.Context, t domain.Task, phase string) {
	at := h.c.cfg.Clock.Now().UTC().Format(time.RFC3339Nano)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(phase, at)})
}

// Wake starts the Box of a done task before a steer reopens it, and holds off the tick's stop until release is called,
// which the caller does once the steer is recorded. started says the Box was stopped. A task with no Box to start, or
// a runner without Box ops, wakes nothing and is no error: the steer and the typing that follow say what holds.
func (c *Control) Wake(ctx context.Context, id domain.TaskID) (started bool, release func(), err error) {
	release = func() {}
	t, err := c.deskOf(ctx, id)
	if errors.Is(err, domain.ErrNoSession) {
		return false, release, nil
	}
	if err != nil {
		return false, release, err
	}
	h, ok := c.held(t.Runner)
	if !ok || !h.boxOps() || t.State != domain.Done {
		return false, release, nil
	}
	m := h.boxLock(id)
	m.Lock()
	h.boxNote(ctx, t, domain.PhaseBoxStarting)
	var out wire.BoxStartReply
	err = call(ctx, h.link, wire.KindBoxStart, wire.BoxStart{Fence: fenceOf(t)}, &out)
	var we *wire.Error
	switch {
	case err == nil:
		return out.Started, sync.OnceFunc(m.Unlock), nil
	case errors.As(err, &we) && we.Code == wire.CodeUnknownOp:
		h.noBox.Store(true)
		err = nil
	case errors.As(err, &we) && we.Code == wire.CodeRefused:
		err = nil
	}
	m.Unlock()
	if err != nil {
		return false, release, fmt.Errorf("start the Box of %s: %w", id, err)
	}
	return false, release, nil
}
