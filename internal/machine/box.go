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
// again under the Box lock: a steer may have reopened it meanwhile, and a command of the reopened task starts its Box.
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
	h.boxMoved(ctx, t, domain.BoxStopped, "")
	h.log.Info("stopped the Box of a done task", "task", t.ID, "run", t.Run)
	return nil
}

func (h *holding) boxNote(ctx context.Context, t domain.Task, phase string) {
	at := h.c.cfg.Clock.Now().UTC().Format(time.RFC3339Nano)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(phase, at)})
}

func (h *holding) boxMoved(ctx context.Context, t domain.Task, s domain.BoxState, why string) {
	h.report(ctx, t.ID, task.Report{Kind: task.BoxMoved, Run: t.Run, Box: s, Text: why})
}

// BoxResult is what asking for a task's Box came to, as the desk is told it.
type BoxResult = wire.BoxResult

const (
	BoxStartedNow  = wire.BoxStarted
	BoxWasRunning  = wire.BoxRunning
	BoxStartFailed = wire.BoxFailed
)

// BoxOutcome answers the command that asked for the Box. Restarted says the Box had run before in this task, so
// processes started in it are gone. SetupFailed is the tail of a setup line that failed in a Box that runs, told only
// on the start that first brought the Box up: the run page keeps it, and a restart does not repeat it.
type BoxOutcome struct {
	Result      BoxResult
	Reason      string
	Restarted   bool
	SetupFailed string
}

// boxCall is a Box start under way, which every command that asks for the Box meanwhile waits on.
type boxCall struct {
	done chan struct{}
	out  BoxOutcome
	err  error
}

// EnsureBox gives a running task's desk its Box, starting it when it does not run, and blocks until the runner
// answers. Commands that ask while a start is under way wait on that start, so the Box is made and set up once. A
// caller that gives up leaves the start to finish: its rows are written all the same, and the next call finds it.
func (c *Control) EnsureBox(ctx context.Context, id domain.TaskID, reason string) (BoxOutcome, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return BoxOutcome{}, err
	}
	if t.State != domain.Running {
		return BoxOutcome{}, fmt.Errorf("box of %s: the task is %s: %w", id, t.State, domain.ErrNoSession)
	}
	h, ok := c.held(t.Runner)
	if !ok {
		return BoxOutcome{}, fmt.Errorf("box of %s: the link moved off this replica: %w", id, domain.ErrNoSession)
	}
	h.mu.Lock()
	if h.boxCalls == nil {
		h.boxCalls = map[domain.TaskID]*boxCall{}
	}
	bc := h.boxCalls[id]
	if bc == nil {
		bc = &boxCall{done: make(chan struct{})}
		h.boxCalls[id] = bc
		h.wg.Go(func() {
			bc.out, bc.err = h.startBox(context.WithoutCancel(ctx), id, reason)
			h.mu.Lock()
			delete(h.boxCalls, id)
			h.mu.Unlock()
			close(bc.done)
		})
	}
	h.mu.Unlock()
	select {
	case <-bc.done:
		return bc.out, bc.err
	case <-ctx.Done():
		return BoxOutcome{}, fmt.Errorf("box of %s: still starting: %w", id, ctx.Err())
	}
}

// startBox sends box.start under the Box lock, so no tick stops the Box meanwhile, and records how it went. What it
// does derives from the Box rows: a Box never made gets its spec, a stopped one is started as it is.
func (h *holding) startBox(ctx context.Context, id domain.TaskID, reason string) (BoxOutcome, error) {
	m := h.boxLock(id)
	m.Lock()
	defer m.Unlock()
	t, err := h.runningHere(ctx, id)
	if err != nil || !h.boxOps() {
		return BoxOutcome{Result: BoxWasRunning}, err
	}
	prior, made, err := h.boxState(ctx, t)
	if err != nil {
		return BoxOutcome{}, err
	}
	var line string
	if !made {
		var failed *BoxOutcome
		if line, failed, err = h.firstLine(ctx, t); failed != nil || err != nil {
			return *failed, err
		}
	}
	// The starting row goes first, so the notes of the start follow it and the run page draws them under the Box.
	if prior != domain.BoxReady && prior != domain.BoxStarting {
		h.boxMoved(ctx, t, domain.BoxStarting, reason)
	}
	start := wire.BoxStart{Fence: fenceOf(t)}
	if !made {
		spec := h.boxSpec(ctx, t, line)
		start.Spec = &spec
	}
	return h.sendBoxStart(ctx, t, prior, start)
}

func (h *holding) runningHere(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := h.c.cfg.Store.Load(ctx, id)
	if err != nil {
		return t, fmt.Errorf("box of %s: %w", id, err)
	}
	if t.State != domain.Running || t.Runner != h.id {
		return t, fmt.Errorf("box of %s: the task is no longer running here: %w", id, domain.ErrNoSession)
	}
	return t, nil
}

// firstLine is the setup line of a Box never made. A line the settings refuse fails the start, with a row that says why.
func (h *holding) firstLine(ctx context.Context, t domain.Task) (string, *BoxOutcome, error) {
	line, err := h.setupLine(ctx, t)
	var refused *RefusedStart
	switch {
	case errors.As(err, &refused):
		h.boxMoved(ctx, t, domain.BoxFailed, refused.Reason)
		return "", &BoxOutcome{Result: BoxStartFailed, Reason: refused.Reason}, nil
	case err != nil:
		return "", &BoxOutcome{}, fmt.Errorf("box of %s: setup line not read: %w", t.ID, err)
	}
	return line, nil, nil
}

// sendBoxStart asks the runner and records the answer. A link cut short records nothing: the runner may carry on.
func (h *holding) sendBoxStart(ctx context.Context, t domain.Task, prior domain.BoxState, start wire.BoxStart) (BoxOutcome, error) {
	var out wire.BoxStartReply
	err := call(ctx, h.link, wire.KindBoxStart, start, &out)
	var we *wire.Error
	switch {
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		h.boxMoved(ctx, t, domain.BoxFailed, we.Msg)
		return BoxOutcome{Result: BoxStartFailed, Reason: we.Msg}, nil
	case err != nil:
		return BoxOutcome{}, fmt.Errorf("box of %s: %w", t.ID, err)
	}
	if prior != domain.BoxReady {
		h.boxMoved(ctx, t, domain.BoxReady, "")
	}
	res := BoxOutcome{Result: BoxWasRunning}
	if prior != domain.BoxReady && prior != domain.BoxStopped {
		res.SetupFailed = out.SetupFailed
	}
	if out.Started {
		res.Result, res.Restarted = BoxStartedNow, prior == domain.BoxReady || prior == domain.BoxStopped
	}
	return res, nil
}

// boxState folds the task's rows to its Box's state, and says whether the Box was made. A runner before lazy Boxes
// made it with the task, and a Box that once ran or stopped exists; one that failed or never started may not.
func (h *holding) boxState(ctx context.Context, t domain.Task) (domain.BoxState, bool, error) {
	if !h.lazy() {
		return domain.BoxReady, true, nil
	}
	var rows []domain.EventRow
	after := int64(0)
	for {
		page, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, after, rowPage)
		if err != nil {
			return "", false, fmt.Errorf("box of %s: read its rows: %w", t.ID, err)
		}
		rows = append(rows, page...)
		if len(page) < rowPage {
			break
		}
		after = page[len(page)-1].Seq
	}
	s, _ := domain.BoxStateOf(rows)
	return s, s == domain.BoxReady || s == domain.BoxStopped, nil
}

const rowPage = 500
