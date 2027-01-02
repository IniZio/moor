package machine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldCommand records the end a watch line tells of a command of a held Box that outlived its call. The runner tells
// every end again on each link, so one that came while no portal listened is heard late, not lost.
func (h *holding) heldCommand(ctx context.Context, l wire.TaskWatchLine) {
	phase, known := domain.ParseCommandPhase(l.State)
	if l.Exec == nil || !known || phase == domain.CommandRunning || h.c.cfg.Boxes == nil {
		return
	}
	e := domain.BoxExec{Key: domain.TaskID(l.Task), N: l.Exec.N}
	if err := h.endCommand(ctx, e, phase, l.Code); err != nil {
		h.log.Warn("the end of a held Box's command not kept", "box", e.Key, "exec", e.N, "err", err)
	}
}

func (h *holding) endCommand(ctx context.Context, e domain.BoxExec, phase domain.CommandPhase, code int) error {
	return h.c.cfg.Boxes.EndBoxCommand(ctx, e, phase, code, h.c.cfg.Clock.Now()) //nolint:wrapcheck // names what it did
}

// lookAfter is how old a command is before the tick asks the runner how it stands.
const lookAfter = time.Minute

// settleCommands asks the runner once per link how each command that still reads as running stands. The runner watches
// only a command that outlived its first wait, so one that ended in a wait a stopping portal cut is told by no line.
// One that runs is watched from the ask on.
func (h *holding) settleCommands(ctx context.Context) error {
	if h.c.cfg.Boxes == nil {
		return nil
	}
	left, err := h.c.cfg.Boxes.UnendedBoxCommands(ctx, h.id, h.c.cfg.Clock.Now().Add(-lookAfter))
	if err != nil {
		return fmt.Errorf("commands of the held Boxes: %w", err)
	}
	for _, e := range left {
		if h.looked[e] {
			continue
		}
		heard, err := h.askCommand(ctx, e)
		if err != nil {
			return fmt.Errorf("look at exec %d of Box %s: %w", e.N, e.Key, err)
		}
		if h.looked == nil {
			h.looked = map[domain.BoxExec]bool{}
		}
		h.looked[e] = heard
	}
	return nil
}

// askCommand asks the runner how e stands and records its end. It is false when the runner refuses for now, as for a
// Box that is not up yet.
func (h *holding) askCommand(ctx context.Context, e domain.BoxExec) (bool, error) {
	var got wire.BoxExecResult
	err := tickCall(ctx, h.link, wire.KindBoxExecWait, wire.BoxExecWait{Fence: heldFence(e.Key), N: e.N}, &got)
	var refused *wire.Error
	switch {
	case errors.As(err, &refused) && refused.Msg == wire.NoExec(string(domain.MainBox), e.N), err == nil && got.Gone:
		return true, h.endCommand(ctx, e, domain.CommandGone, 0)
	case errors.As(err, &refused):
		return false, nil
	case err == nil && got.Ended:
		return true, h.endCommand(ctx, e, domain.CommandEnded, got.ExitCode)
	}
	return true, err
}
