package machine

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// settleState brings the state a Prepare task saves to its end before the agent gets the Box, and tells a state that
// failed as a failed setup. It goes on from the phase the row is in, so a start cut short is settled by the next one.
func (h *holding) settleState(ctx context.Context, t domain.Task, name domain.BoxName, start wire.BoxStart, out *wire.BoxStartReply) error {
	w := h.c.cfg.Warm
	if w == nil || !t.MaySave() || name != domain.MainBox || start.Spec == nil {
		return nil
	}
	row, err := w.Advance(ctx, t, setupStep(*t.Prepare, start, *out))
	for err == nil && row.Phase.Preparing() {
		var step domain.PrepareStep
		if step, err = h.saveStep(ctx, t, row); err == nil {
			row, err = w.Advance(ctx, t, step)
		}
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil
	case err != nil:
		return fmt.Errorf("box of %s: save its state: %w", t.ID, err)
	case row.Phase == domain.WarmFailed && out.SetupFailed == "":
		out.SetupFailed = row.Failure + "\n" + row.Output
	}
	return nil
}

// setupStep is how the first setup ended. Setup that did not run as the key says makes no state of that key.
func setupStep(p domain.Prepare, start wire.BoxStart, out wire.BoxStartReply) domain.PrepareStep {
	s := domain.PrepareStep{From: domain.WarmPreparing}
	switch {
	case start.Fresh:
		s.Failure = "the Box was started without the setup command"
	case start.Spec.Setup != p.Setup:
		s.Failure = "the setup command changed before this task ran it"
	case out.SetupFailed != "":
		s.Failure, s.Output = "the setup command failed", out.SetupFailed
	}
	return s
}

// saveStep asks the runner for the step the row's phase names. An error is an ask cut short, which is sent again.
func (h *holding) saveStep(ctx context.Context, t domain.Task, row domain.WarmRow) (domain.PrepareStep, error) {
	s := domain.PrepareStep{From: row.Phase}
	var err error
	if row.Phase == domain.WarmSaving {
		var out wire.WarmSaveReply
		err = call(ctx, h.link, wire.KindWarmSave, wire.WarmSave{Fence: fenceOf(t), Key: row.Key, Dir: row.Dir}, &out)
		s.State = warmStateOf(out.State)
	} else {
		var out wire.WarmCheckReply
		err = call(ctx, h.link, wire.KindWarmCheck, wire.WarmCheck{Fence: fenceOf(t), Key: row.Key, Dir: row.Dir, Setup: t.Prepare.Setup}, &out)
		if s.Output = out.Output; out.SetupFailed != "" {
			s.Failure, s.Output = "the setup command failed when it ran a second time", out.SetupFailed
		}
	}
	var we *wire.Error
	switch {
	case !errors.As(err, &we) || we.Code == wire.CodeCancelled || we.Code == wire.CodeBusy:
		return s, err
	case we.Code == wire.CodeUnknownOp:
		s.Failure = "the state could not be saved: this machine's runner is too old"
	default:
		s.Failure = "the state could not be saved: " + we.Msg
	}
	return s, nil
}

func warmStateOf(s wire.WarmState) domain.WarmState {
	return domain.WarmState{Key: s.Key, Image: s.Image, Volume: s.Volume, BuiltAt: s.BuiltAt, Commit: s.Commit, Output: s.Output, ImageBytes: s.ImageBytes}
}

// resumeSaves asks again for the Box of each task whose save or check this machine has not answered, as after the runner
// or the portal restarted. A start under way is left to finish.
func (h *holding) resumeSaves(ctx context.Context) {
	if h.c.cfg.Warm == nil {
		return
	}
	ids, err := h.c.cfg.Warm.Saves(ctx, h.id)
	if err != nil {
		h.log.Warn("unfinished saves not read", "err", err)
		return
	}
	for _, id := range ids {
		h.mu.Lock()
		busy := h.boxCalls[boxKey{id, domain.MainBox}] != nil
		h.mu.Unlock()
		if busy {
			continue
		}
		h.wg.Go(func() {
			if _, err := h.c.EnsureBox(ctx, id, domain.MainBox, false, "save its state"); err != nil {
				h.log.Info("save not finished", "task", id, "err", err)
			}
		})
	}
}

// savingRefusal keeps a command out of the main Box until its state is saved, so the state holds what setup left alone.
func (h *holding) savingRefusal(ctx context.Context, t domain.Task, name domain.BoxName) error {
	if h.c.cfg.Warm == nil || !t.MaySave() || name != domain.MainBox {
		return nil
	}
	row, err := h.c.cfg.Warm.Preparation(ctx, t)
	if errors.Is(err, domain.ErrNotFound) || err == nil && !row.Phase.Preparing() {
		return nil
	}
	if err != nil {
		return fmt.Errorf("box of %s: read its state: %w", t.ID, err)
	}
	return fmt.Errorf("box of %s: its state is being saved, box_start waits for it: %w", t.ID, domain.ErrRefused)
}
