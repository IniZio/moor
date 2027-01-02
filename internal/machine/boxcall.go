package machine

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// boxCall is a Box start under way, which every command that asks for the Box meanwhile waits on.
type boxCall struct {
	done chan struct{}
	out  BoxOutcome
	err  error
}

// running is true while the start is under way, and false for none or one whose answer waits for a caller.
func (bc *boxCall) running() bool {
	if bc == nil {
		return false
	}
	select {
	case <-bc.done:
		return false
	default:
		return true
	}
}

// EnsureBox gives a running task's desk its Box of that name, starting it when it does not run, and blocks until the
// runner answers. A fresh Box not yet made has no warm state and no setup. Commands that ask while a start is under
// way wait on that start, so the Box is made and set up once. A caller that gives up leaves the start to finish: its
// rows are written all the same, and the next call finds it.
func (c *Control) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (BoxOutcome, error) {
	h, err := c.holder(ctx, id)
	if err != nil {
		return BoxOutcome{}, err
	}
	k := boxKey{id, name}
	bc := h.startCall(ctx, k, fresh, reason)
	select {
	case <-bc.done:
		// A caller that has gone must not take the answer a later one waits for, which select picks at random.
		if ctx.Err() != nil {
			break
		}
		return h.answer(k, bc)
	case <-ctx.Done():
	}
	return BoxOutcome{}, fmt.Errorf("box %s of %s: still starting: %w", name, id, ctx.Err())
}

// answer takes the answer of the ended start bc of Box k, so the next ask starts afresh.
func (h *holding) answer(k boxKey, bc *boxCall) (BoxOutcome, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.boxCalls[k] == bc {
		delete(h.boxCalls, k)
	}
	out := bc.out
	out.Setup = h.setups[k]
	return out, bc.err
}

// askCutStarts asks again, on a new link, for each Box of the machine's running tasks whose rows still say starting: a
// start the last link or the runner's restart cut wrote no answer. Each goes through startCall, so one a desk already
// asked for on this link is joined, not sent twice. Each is asked again as the rows say the cut start was: fresh or not.
func (h *holding) askCutStarts(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	left, err := h.leftStarting(ctx)
	if err != nil {
		h.log.Warn("Box starts left starting not read", "err", err)
	}
	for _, s := range left {
		k := s.key
		bc := h.startCall(ctx, k, s.fresh, "")
		h.wg.Go(func() {
			select {
			case <-bc.done:
			case <-ctx.Done():
				return
			}
			out, err := h.answer(k, bc)
			h.log.Info("asked again for a Box start a cut left starting", "task", k.task, "box", k.name, "result", out.Result, "err", err)
		})
	}
}

type startingBox struct {
	key   boxKey
	fresh bool
	slots int
	since time.Time
}

// leftStarting is each Box of the machine's running tasks whose rows say starting, or queued since a time.
func (h *holding) leftStarting(ctx context.Context) ([]startingBox, error) {
	ts, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return nil, fmt.Errorf("tasks on the host: %w", err)
	}
	var out []startingBox
	for _, t := range ts {
		if !t.State.HasSession() {
			continue
		}
		boxes, err := h.startingOf(ctx, t)
		if err != nil {
			return out, err
		}
		out = append(out, boxes...)
	}
	return out, nil
}

func (h *holding) startingOf(ctx context.Context, t domain.Task) ([]startingBox, error) {
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		return nil, err
	}
	var out []startingBox
	for _, b := range boxes {
		if b.State == domain.BoxStarting || b.State == domain.BoxQueued {
			out = append(out, startingBox{boxKey{t.ID, b.Name}, b.Fresh, t.Slots(), b.Since})
		}
	}
	return out, nil
}

// startCall is the start of Box k under way, begun when none is.
func (h *holding) startCall(ctx context.Context, k boxKey, fresh bool, reason string) *boxCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.boxCalls == nil {
		h.boxCalls = map[boxKey]*boxCall{}
	}
	bc := h.boxCalls[k]
	if bc != nil {
		return bc
	}
	bc = &boxCall{done: make(chan struct{})}
	h.boxCalls[k] = bc
	h.wg.Go(func() {
		began := time.Now()
		bc.out, bc.err = h.startBox(context.WithoutCancel(ctx), k.task, k.name, fresh, reason)
		bc.out.Reach = reachOf(k.name)
		h.mu.Lock()
		if bc.err != nil {
			delete(h.boxCalls, k)
		} else {
			h.noteSetup(k, bc.out, time.Since(began))
		}
		h.mu.Unlock()
		close(bc.done)
	})
	return bc
}

// noteSetup keeps how the setup of the run a start began went, or drops what an earlier run's setup left when this
// start began a run that ran none. A start that found the Box running changes nothing. The caller holds h.mu.
func (h *holding) noteSetup(k boxKey, out BoxOutcome, took time.Duration) {
	if out.Result == BoxWasRunning {
		return
	}
	delete(h.setups, k)
	if !out.setupRan {
		return
	}
	if h.setups == nil {
		h.setups = map[boxKey]*wire.BoxSetup{}
	}
	h.setups[k] = &wire.BoxSetup{Took: took, Failed: out.SetupFailed}
}
