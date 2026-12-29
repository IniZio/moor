package machine

import (
	"context"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func (h *holding) revives() bool { return h.proto >= wire.ProtoRevive }

// partsOf reads a task's listed parts. A runner before ProtoPartRevive tells no times, so each part is taken to exit now
// and to have been started by the newest revive noted, at revived.
func (h *holding) partsOf(listed []wire.ListedPart, revived, now time.Time) []domain.ListedPart {
	states := map[string]domain.PartState{"exited": domain.PartExited, "dead": domain.PartDead, wire.PartMissing: domain.PartMissing}
	out := make([]domain.ListedPart, len(listed))
	for i, p := range listed {
		out[i] = domain.ListedPart{Name: p.Name, State: states[p.State], Code: p.ExitCode, Finished: p.FinishedAt, Revived: p.RevivedAt}
		if h.proto < wire.ProtoPartRevive {
			out[i].Finished, out[i].Revived = now, revived
		}
	}
	return out
}

// revivedAt is when each task with a session was last revived, zero for never, read before the runner lists its tasks:
// a revive another replica noted after its runner answered then shows here beside the parts it started. A task whose
// read failed has no entry, so no tick decides on it blind. A runner before ProtoRevive is asked nothing.
func (h *holding) revivedAt(ctx context.Context, on []domain.Task) map[domain.TaskID]time.Time {
	at := map[domain.TaskID]time.Time{}
	if !h.revives() {
		return at
	}
	for _, t := range on {
		if !t.State.HasSession() {
			continue
		}
		row, _, err := h.c.cfg.Store.NewestNote(ctx, t.ID, domain.PhaseRevived)
		if err != nil {
			h.log.Warn("the newest revive not read", "task", t.ID, "err", err)
			continue
		}
		at[t.ID] = row.At
	}
	return at
}

func (h *holding) revive(ctx context.Context, t domain.Task) {
	h.inFlight(t.ID, func() { h.sendRevive(ctx, t) })
}

// sendRevive sends the same start of the same fence with Revive and the written summary, for a launcher with no session
// of its own, then notes the revive and types the line it owes. The reply carries no commit, so the lock stays as it
// is. A start the runner refused fails the task with its reason; one cut short is sent again by a later tick while the
// parts are down.
func (h *holding) sendRevive(ctx context.Context, t domain.Task) {
	cur, err := h.c.cfg.Store.Load(ctx, t.ID)
	if err != nil || !cur.State.HasSession() || cur.Run != t.Run {
		h.log.Info("revive not sent: the task was not read or moved", "task", t.ID, "err", err)
		return
	}
	rows, err := h.c.rowsOf(ctx, cur.ID)
	if err != nil {
		h.log.Warn("revive held back: the conversation was not read", "task", cur.ID, "err", err)
		return
	}
	s := h.startOf(ctx, cur)
	s.Revive, s.LazyBox, s.Handover = true, true, domain.Handover(cur.Prompt, rows)
	if cur.Lock != nil {
		s.Prefetch, s.Repos = prefetchOf(cur)
	}
	var we *wire.Error
	var reply wire.TaskStartReply
	switch err := call(ctx, h.link, wire.KindTaskStart, s, &reply); {
	case err == nil:
	case errors.As(err, &we) && we.Code == wire.CodeBusy:
		h.log.Info("revive held back", "task", cur.ID, "reason", we.Msg)
		return
	case errors.As(err, &we) && we.Code != wire.CodeCancelled:
		if err := h.fail(ctx, cur, we.Msg); err != nil {
			h.log.Warn("a refused revive not failed", "task", cur.ID, "err", err)
		}
		return
	default:
		h.log.Info("revive cut short", "task", cur.ID, "err", err)
		return
	}
	if reply.Joined {
		h.log.Info("revived the exited containers of a task whose desk ran on", "task", cur.ID)
		return
	}
	h.log.Info("revived a task whose containers exited", "task", cur.ID)
	h.noteRevived(ctx, cur, reply.Summary)
}

func (h *holding) noteRevived(ctx context.Context, t domain.Task, summary bool) {
	out, err := h.c.cfg.Tasks.Report(ctx, t.ID, task.Report{Kind: task.Revived, Run: t.Run, Summary: summary})
	if err != nil {
		h.log.Warn("revive not noted", "task", t.ID, "err", err)
		return
	}
	h.typeRevived(ctx, out.Task)
}

// typeRevived types the line a revive owes t's agent, under its id so the runner types it once, until it is noted out.
func (h *holding) typeRevived(ctx context.Context, t domain.Task) {
	if !t.State.HasSession() || !h.revives() || h.typing(t.ID) {
		return
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-wakeTail), wakeTail)
	if err != nil {
		h.log.Warn("the rows of a revive not read", "task", t.ID, "err", err)
		return
	}
	id, line, owed := domain.RevivedOwed(t.Run, rows)
	if !owed {
		return
	}
	if _, err := h.c.TypeHeld(ctx, t.ID, line, id); err != nil {
		h.log.Warn("the line of a revive not typed", "task", t.ID, "err", err)
	}
}
