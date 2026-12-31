package machine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// wakeLine is a task on this machine to give a slot again: one that waited for the tasks it started, which have all
// ended, with the line of how they did, or one that gave up its slot and wants it back, with no line.
type wakeLine struct {
	t    domain.Task
	line string
}

// wakeable is, oldest first, the tasks on this machine that wait for the tasks they started once those all ended, or for
// the slot they gave up, and the room they leave for queued tasks. A wake goes ahead of any queued task: one whose slots do not fit wakes nobody
// after it and is the room's Wake, which no queued task passes.
func (h *holding) wakeable(ctx context.Context, m domain.Machine) ([]wakeLine, domain.Room, error) {
	h.takeBoxes(ctx, m)
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return nil, domain.Room{}, fmt.Errorf("tasks on the host: %w", err)
	}
	boxes, err := h.heldOn(ctx)
	if err != nil {
		return nil, domain.Room{}, err
	}
	hs := holders(on)
	free := h.slotsFree(m, hs, boxes)
	room := domain.Room{
		Slots: h.slotsOf(m), Holders: taskIDs(hs), Updating: m.Update.State == domain.UpdateUpdating, Draining: !m.DrainingSince.IsZero(),
		Proto: h.proto, Typed: h.c.cfg.Lock != nil,
	}
	if free <= 0 {
		room.Free, room.Taken, room.Boxes = max(free, 0), slotsWith(hs, h.listed, boxes), heldSlots(hs, boxes)
		return nil, room, nil
	}
	var out []wakeLine
	for _, t := range on {
		w, ok := h.endedLine(ctx, t)
		if !ok {
			continue
		}
		adds := slotsWith(append(slices.Clip(hs), t), h.listed, boxes) - slotsWith(hs, h.listed, boxes)
		if adds > free {
			room.Wake = &domain.QueuedTask{ID: t.ID, Slots: adds}
			break
		}
		out, hs, free = append(out, w), append(hs, t), free-adds
		room.Holders = append(room.Holders, t.ID)
	}
	room.Free, room.Taken, room.Boxes = max(free, 0), slotsWith(hs, h.listed, boxes), heldSlots(hs, boxes)
	return out, room, nil
}

func taskIDs(ts []domain.Task) []domain.TaskID {
	out := make([]domain.TaskID, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

// endedLine is t with its line once t waits for the tasks it started and they have all ended, or t alone when it wants its
// slot back.
func (h *holding) endedLine(ctx context.Context, t domain.Task) (wakeLine, bool) {
	if t.WantsSlot() {
		return wakeLine{t: t}, true
	}
	if !t.WaitsForStarted() || h.c.cfg.StartsEnded == nil {
		return wakeLine{}, false
	}
	line, ended, err := h.c.cfg.StartsEnded(ctx, t.ID)
	if err != nil {
		h.log.Warn("started tasks not read", "task", t.ID, "err", err)
	}
	if err != nil || !ended {
		return wakeLine{}, false
	}
	return wakeLine{t: t, line: line}, true
}

// wake moves a task that waited for the tasks it started back to running, then types the line of how they came out into
// its terminal, so the agent acts on the line only once its tools work again. A move not written leaves it waiting for
// the next tick and types nothing.
func (h *holding) wake(ctx context.Context, w wakeLine) {
	if w.t.WantsSlot() {
		h.giveSlotBack(ctx, w.t)
		return
	}
	out, err := h.c.cfg.Tasks.Report(ctx, w.t.ID, task.Report{Kind: task.StartsEnded, Run: w.t.Run, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("not woken", "task", w.t.ID, "err", err)
		return
	}
	h.typeWakeLine(ctx, wakeLine{t: out.Task, line: w.line})
}

// typeWakeLine types the line of a woken task under its id, so a runner that typed it drops a repeat, and notes it out
// once the runner took it: typed, or held, which the runner keeps and types itself. A line the link did not take has no
// note, so retypeWakeLines sends it again on the next tick.
func (h *holding) typeWakeLine(ctx context.Context, w wakeLine) {
	if !h.woken(ctx, w.t) || h.typing(w.t.ID) {
		return
	}
	id := domain.StartsEndedLineID(w.t.Run, w.line)
	send := wire.TermSend{Task: string(w.t.ID), Text: w.line, ID: id}
	if err := call(ctx, h.link, wire.KindTermSend, send, &wire.TermSendReply{}); err != nil {
		h.log.Warn("the line of its started tasks not typed", "task", w.t.ID, "err", err)
		return
	}
	h.report(ctx, w.t.ID, task.Report{Kind: task.Noted, Run: w.t.Run, Text: domain.NoteText(domain.PhaseLineOut, id)})
}

// wakeTail is how many of a running task's newest rows are read for its wake. An agent whose line did not arrive idles,
// so its wake stays among them; one that works soon pushes it out, and is read no more.
const wakeTail = 50

// retypeWakeLines types again the line of each running task on this machine that its wake owes still: its newest state
// row is the wake, and no note after it says the line went out. It does the same for a slot given back, and types the
// held lines of a task with a session that no note says went in, a kept done task's too.
func (h *holding) retypeWakeLines(ctx context.Context) {
	on, err := h.c.cfg.Store.TasksToType(ctx, h.id, h.c.cfg.Clock.Now(), heldTail)
	if err != nil {
		h.log.Warn("woken tasks not read", "err", err)
		return
	}
	for _, t := range on {
		if w, owed := h.owedLine(ctx, t); owed {
			h.typeWakeLine(ctx, w)
		}
		h.typeOwed(ctx, t)
		h.handOwed(ctx, t)
		h.tellCommands(ctx, t)
		h.typeRevived(ctx, t)
	}
}

// owedLine is the line of how t's started tasks ended, when t runs and its wake has not typed it yet.
func (h *holding) owedLine(ctx context.Context, t domain.Task) (wakeLine, bool) {
	if t.State != domain.Running || h.c.cfg.StartsEnded == nil {
		return wakeLine{}, false
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-wakeTail), wakeTail)
	after, woken := domain.AfterWake(rows)
	if err != nil || !woken {
		return wakeLine{}, false
	}
	line, ended, err := h.c.cfg.StartsEnded(ctx, t.ID)
	if err != nil || !ended || domain.LinesOut(after)[domain.StartsEndedLineID(t.Run, line)] {
		return wakeLine{}, false
	}
	return wakeLine{t: t, line: line}, true
}

// holders is the tasks on the machine that hold slots: all but those that wait and gave theirs up.
func holders(on []domain.Task) []domain.Task {
	return slices.DeleteFunc(slices.Clone(on), domain.Task.HoldsNoSlot)
}

// slotsTaken is the one count of the slots taken on a machine, for a task and a Box alike: the slots the holders take and
// the running Boxes of every other listed task, as slotParts tells them apart.
func slotsTaken(holders []domain.Task, listed []wire.ListedTask) int {
	held, loose := slotParts(holders, listed)
	return held + loose
}

func andList(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// slotsWith is slotsTaken with the held Boxes heldSlots names.
func slotsWith(holders []domain.Task, listed []wire.ListedTask, boxes []domain.Box) int {
	return slotsTaken(holders, listed) + len(heldSlots(holders, boxes))
}

// heldSlots is the held Boxes that take a slot each: those made or running with no holder working in them. One a holder
// works in is that task's Box, in the slots it holds, and one asleep or stopped takes none.
func heldSlots(holders []domain.Task, boxes []domain.Box) []domain.BoxHolder {
	var out []domain.BoxHolder
	for _, b := range boxes {
		if b.State.TakesSlot() && !slices.ContainsFunc(holders, func(t domain.Task) bool { return b.Task != "" && t.ID == b.Task }) {
			out = append(out, domain.BoxHolder{Key: b.Key, Name: b.Name, Owner: b.Owner})
		}
	}
	return out
}

// slotParts is the two parts of the slots taken. Each task that holds slots takes what it holds, or more while it runs
// more Boxes than that; a task holds one slot for its main Box when its saved task does not say. Every other task the
// runner lists, a kept one or one that waits with no slot, takes one for each running Box beside its main
// one: those are the loose Boxes.
func slotParts(holders []domain.Task, listed []wire.ListedTask) (held, loose int) {
	beside := map[domain.TaskID]int{}
	for _, lt := range listed {
		beside[domain.TaskID(lt.Task)] += len(slices.DeleteFunc(runningBoxes(lt), func(b domain.BoxName) bool { return b == domain.MainBox }))
	}
	for _, t := range holders {
		held += max(t.Slots(), 1+beside[t.ID])
		delete(beside, t.ID)
	}
	for _, b := range beside {
		loose += b
	}
	return held, loose
}

// slotsFree is the slots the machine gives tasks now: none while it is revoked or updates. A draining machine gives them
// to the tasks on it that it must finish, and placement gives them no new task.
func (h *holding) slotsFree(m domain.Machine, hs []domain.Task, boxes []domain.Box) int {
	if !m.RevokedAt.IsZero() || m.Update.State == domain.UpdateUpdating {
		return 0
	}
	return h.slotsOf(m) - slotsWith(hs, h.listed, boxes)
}

// slotsOf is the slots the machine runs tasks in now: the number a person set on its row, which any replica may have
// changed since the link came up, and else what this link's runner said.
func (h *holding) slotsOf(m domain.Machine) int { return domain.EffectiveSlots(m.SlotsSet, h.slots) }
