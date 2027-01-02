package machine

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// queueRead is what one pass read of the queued tasks, in queue order: each as placement weighs it, each task read, the
// run ahead of each that waits behind one, and those held back as their run ahead was not read.
type queueRead struct {
	order []domain.TaskID
	place map[domain.TaskID]domain.PlaceTask
	tasks map[domain.TaskID]domain.Task
	ahead map[domain.TaskID]domain.Task
	held  map[domain.TaskID]bool
	def   domain.RunnerID
}

// offered reads the head of the queue and places it in room. It reads further only when the read was full and Place
// took more tasks out of the walk than before, or the store held more back. A room that takes no task reads nothing.
func (h *holding) offered(ctx context.Context, room domain.Room) (*queueRead, domain.Placement, error) {
	q := &queueRead{place: map[domain.TaskID]domain.PlaceTask{}, tasks: map[domain.TaskID]domain.Task{}, ahead: map[domain.TaskID]domain.Task{}, held: map[domain.TaskID]bool{}}
	var p domain.Placement
	if !room.Takes() {
		return q, p, nil
	}
	ms, err := h.c.cfg.Store.Machines(ctx)
	if err != nil {
		return nil, p, fmt.Errorf("read the default host: %w", err)
	}
	q.def = domain.DefaultHost(ms)
	head := room.Free
	if room.ByBox {
		head = 1
	}
	for skipped := 0; ; {
		limit := head + skipped
		ids, err := h.c.cfg.Store.WaitingTasks(ctx, limit)
		if err != nil {
			return nil, p, fmt.Errorf("waiting tasks: %w", err)
		}
		p = domain.Place(h.id, room, h.read(ctx, q, ids, room))
		n := len(q.held) + p.Skipped()
		if n == skipped || len(ids) < limit {
			return q, p, nil
		}
		skipped = n
	}
}

// read is ids as placement weighs them, each read once a pass, leaving out those the store holds back.
func (h *holding) read(ctx context.Context, q *queueRead, ids []domain.TaskID, room domain.Room) []domain.PlaceTask {
	var out []domain.PlaceTask
	for _, id := range ids {
		if _, seen := q.place[id]; !seen && !q.held[id] {
			h.gather(ctx, q, id, room)
		}
		if pt, ok := q.place[id]; ok {
			out = append(out, pt)
		}
	}
	return out
}

// gather reads the task id and the run ahead of it into q. A task that cannot be read is offered and holds one slot. A
// task whose containers the runner listed last is held back: they are its run before a reopen, which the tick removes, and
// a start on them would type the restart line in place of the task's prompt. A task in a held Box is its Box host's take.
func (h *holding) gather(ctx context.Context, q *queueRead, id domain.TaskID, room domain.Room) {
	t, err := h.c.cfg.Store.Load(ctx, id)
	if err != nil {
		q.order, q.place[id] = append(q.order, id), domain.PlaceTask{ID: id, Slots: 1}
		return
	}
	if t.InBox != "" || slices.ContainsFunc(h.listed, func(lt wire.ListedTask) bool { return lt.Task == string(id) }) {
		q.held[id] = true
		return
	}
	ahead, ok := h.runAhead(ctx, t)
	if !ok {
		q.held[id] = true
		return
	}
	var behind domain.TaskID
	if ahead != nil {
		q.ahead[id], behind = *ahead, ahead.ID
	}
	q.order, q.tasks[id], q.place[id] = append(q.order, id), t, PlaceTaskOf(t, behind, q.def, h.id, room)
}

// waitNote is the phase of the note a verdict of its kind gives, and its text. A kind with no entry, and an empty text, give no note.
type waitNote struct {
	phase string
	text  func(h *holding, q *queueRead, t domain.Task, v domain.PlaceVerdict) string
}

var waitNotes = map[domain.WaitKind]waitNote{
	domain.WaitBehindRun: {domain.PhaseQueuedBehind, func(_ *holding, q *queueRead, t domain.Task, _ domain.PlaceVerdict) string {
		a := q.ahead[t.ID]
		return string(a.Spec.Name) + " #" + string(a.ID)
	}},
	domain.WaitMachineSmall: {domain.PhaseQueuedForMachine, func(h *holding, _ *queueRead, t domain.Task, v domain.PlaceVerdict) string {
		return fmt.Sprintf("waits for a host with %d slots; %s has %d", t.Slots(), h.id, v.Slots)
	}},
	domain.WaitOtherMachine: {domain.PhaseQueuedForMachine, func(_ *holding, _ *queueRead, t domain.Task, v domain.PlaceVerdict) string {
		if t.Prepare == nil {
			return ""
		}
		return "waits for " + string(v.Machine) + ", the host it prepares"
	}},
	domain.WaitRunnerOld: {domain.PhaseQueuedForRunner, func(_ *holding, _ *queueRead, _ domain.Task, v domain.PlaceVerdict) string {
		return v.Detail
	}},
}

// noteWaits notes on each task of the pass why the machine left it, once a pass. The note reads the same on every
// tick, so a task gets it once.
func (h *holding) noteWaits(ctx context.Context, q *queueRead, p domain.Placement) {
	for _, id := range q.order {
		v, waits := p.Waits[id]
		n, noted := waitNotes[v.Kind]
		t, read := q.tasks[id]
		if !waits || !noted || !read {
			continue
		}
		if text := n.text(h, q, t, v); text != "" {
			h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(n.phase, text)})
		}
	}
}

// inFlight runs do beside the tick unless a start of the task runs already from this link.
func (h *holding) inFlight(id domain.TaskID, do func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.starting[id] {
		return
	}
	h.starting[id] = true
	h.wg.Go(func() {
		do()
		h.mu.Lock()
		delete(h.starting, id)
		h.mu.Unlock()
	})
}
