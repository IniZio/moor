package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// walked is a queued task as one read of the queue gave it: the task, nil when it could not be read, and the run of its
// saved task it waits behind, empty when none.
type walked struct {
	id     domain.TaskID
	t      *domain.Task
	behind domain.TaskID
}

// queuedWaits is the wait of each queued task of ts, as the live machines of ms say it: Place decides it on the room each
// stored, over the queue up to the last of ts. The caller has asked each task of ts for the run of its saved task ahead of
// it, so none waits behind one here. A queue that could not be read, or that lacks a task, leaves that task first in it.
func (s *server) queuedWaits(ctx context.Context, ms []domain.Machine, ts []domain.Task) map[domain.TaskID]domain.Wait {
	out := map[domain.TaskID]domain.Wait{}
	if len(ts) == 0 {
		return out
	}
	queue, err := s.deps.Machines.Queue(ctx)
	if err != nil {
		queue = nil
	}
	at := map[domain.TaskID]int{}
	for i, q := range queue {
		at[q.ID] = i
	}
	asked, last := map[domain.TaskID]domain.Task{}, -1
	for _, t := range ts {
		i, queued := at[t.ID]
		if !queued {
			s.waitsOver(ctx, ms, []domain.QueuedTask{{ID: t.ID, Slots: t.Slots()}}, map[domain.TaskID]domain.Task{t.ID: t}, out)
			continue
		}
		asked[t.ID], last = t, max(last, i)
	}
	if last >= 0 {
		s.waitsOver(ctx, ms, queue[:last+1], asked, out)
	}
	return out
}

// waitsOver adds to out the wait of each task of asked, which order holds, with order the queue up to the last of them. Each
// machine places the queue once.
func (s *server) waitsOver(ctx context.Context, ms []domain.Machine, order []domain.QueuedTask, asked map[domain.TaskID]domain.Task, out map[domain.TaskID]domain.Wait) {
	queue := s.read(ctx, order, asked)
	placed := map[domain.RunnerID]domain.Placement{}
	place := func(m domain.Machine) domain.Placement {
		p, done := placed[m.ID]
		if !done {
			p = s.placeOn(m, domain.DefaultHost(ms), queue)
			placed[m.ID] = p
		}
		return p
	}
	for _, q := range order {
		if t, ok := asked[q.ID]; ok {
			out[q.ID] = t.QueuedWait(ms, s.now(), place)
		}
	}
}

// read is the tasks of order, each read once, as a machine's pass reads them. A task that cannot be read holds one slot. A
// task whose run ahead cannot be read, and one in a held Box, are left out, as the pass holds them back.
func (s *server) read(ctx context.Context, order []domain.QueuedTask, asked map[domain.TaskID]domain.Task) []walked {
	out := make([]walked, 0, len(order))
	for _, q := range order {
		t, known := asked[q.ID]
		if !known {
			var err error
			if t, err = s.deps.Tasks.Load(ctx, q.ID); err != nil {
				out = append(out, walked{id: q.ID})
				continue
			}
		}
		if t.InBox != "" {
			continue
		}
		behind, ok := s.behind(ctx, t, known)
		if ok {
			out = append(out, walked{id: q.ID, t: &t, behind: behind})
		}
	}
	return out
}

// behind is the run ahead of t that it waits behind, empty when none, and false when it cannot be read. A task the caller
// asked for waits behind none.
func (s *server) behind(ctx context.Context, t domain.Task, asked bool) (domain.TaskID, bool) {
	if _, byTask := t.StartedByTask(); asked || !byTask {
		return "", true
	}
	ahead, found, err := s.deps.Tasks.RunAhead(ctx, t)
	if err != nil {
		return "", false
	}
	if found {
		return ahead.ID, true
	}
	return "", true
}

// placeOn is what machine m does with queue on the room its link stored, held back while its host is short.
func (s *server) placeOn(m domain.Machine, def domain.RunnerID, queue []walked) domain.Placement {
	weighed := make([]domain.PlaceTask, len(queue))
	for i, w := range queue {
		weighed[i] = domain.PlaceTask{ID: w.id, Slots: 1}
		if w.t == nil {
			continue
		}
		if s.deps.PlaceTaskOf != nil {
			weighed[i] = s.deps.PlaceTaskOf(*w.t, w.behind, def, m.ID, *m.Room)
		} else {
			weighed[i] = domain.PlaceTask{ID: w.id, Slots: w.t.Slots(), BehindRun: w.behind}
		}
	}
	return domain.Place(m.ID, *m.Room, weighed).HeldBack(m.Short)
}
