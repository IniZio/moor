package web

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// queueOfThree is one linked host with a slot free and a queue whose head, task 2680, holds two slots and so goes first.
type queueOfThree struct{ noMachines }

func (queueOfThree) Machines(context.Context) ([]domain.Machine, error) {
	room := domain.Room{Slots: 2, Free: 1, Taken: 1, Holders: []domain.TaskID{"2678"}}
	return []domain.Machine{stored("m1", "", room)}, nil
}

func (queueOfThree) Queue(context.Context) ([]domain.QueuedTask, error) {
	return []domain.QueuedTask{{ID: "2680", Slots: 2}, {ID: "2681", Slots: 1}, {ID: "2682", Slots: 1}}, nil
}

// queuedByID reads each task of the queue by its id.
type queuedByID struct {
	parentTask
	by map[domain.TaskID]domain.Task
}

func (q queuedByID) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	return q.by[id], nil
}

// queuedIn is a queued task that holds one slot, and two when it is task 2680, in the held Box box when that is set.
func queuedIn(id, box domain.TaskID) domain.Task {
	t := mapRun(id, domain.Queued)
	t.Boxes, t.InBox = 1, box
	if id == "2680" {
		t.Boxes = 2
	}
	return t
}

func TestAQueuedTaskNamesItsHeldBoxNotTheHostQueue(t *testing.T) {
	const box domain.TaskID = "box-1"
	for _, c := range []struct {
		name  string
		box   domain.Box
		task  domain.Task
		want  string
		short string
	}{
		{
			"a Box a task works in",
			domain.Box{Key: box, Name: "setupgate", State: domain.HeldBoxRunning, Task: "2678"},
			queuedIn("2681", box),
			"Queued for Box setupgate. Box setupgate has task 2678 working in it. This task starts once that one ends.", "queued for its Box",
		},
		{
			"a Box still being made",
			domain.Box{Key: box, Name: "setupgate", State: domain.HeldBoxCreating},
			queuedIn("2681", box),
			"Queued for Box setupgate. Box setupgate is still being made. This task starts once it is ready.", "queued for its Box",
		},
		{
			"no Box, behind a task that holds two slots",
			domain.Box{Key: box, Name: "setupgate", State: domain.HeldBoxRunning, Task: "2678"},
			queuedIn("2682", ""),
			"Queued behind #2680. It is ahead in the queue and waits for 2 free slots.", "queued behind #2680",
		},
	} {
		tasks := queuedByID{by: map[domain.TaskID]domain.Task{"2680": queuedIn("2680", ""), "2681": queuedIn("2681", box), "2682": queuedIn("2682", "")}}
		s := &server{deps: Deps{Tasks: tasks, Machines: queueOfThree{}, HeldBoxes: &heldKeeper{boxes: []domain.Box{c.box}}}}
		v := s.waitsFor(context.Background(), c.task)
		if v == nil || v.Line() != c.want || waitTag(v) != c.short {
			t.Errorf("%s: wait %+v, want %q tagged %q", c.name, v, c.want, c.short)
		}
	}
}

// boxFirst is one linked host with a slot free and a queue whose head, task 2681, is the one in a held Box, then 2682.
type boxFirst struct{ noMachines }

func (boxFirst) Machines(context.Context) ([]domain.Machine, error) {
	return queueOfThree{}.Machines(context.Background())
}

func (boxFirst) Queue(context.Context) ([]domain.QueuedTask, error) {
	return []domain.QueuedTask{{ID: "2681", Slots: 2}, {ID: "2682", Slots: 1}}, nil
}

func TestATaskInAHeldBoxIsNotAheadOfAnotherInTheQueue(t *testing.T) {
	const box domain.TaskID = "box-1"
	for _, slots := range []int{1, 2} {
		inBox := queuedIn("2681", box)
		inBox.Boxes = slots
		tasks := queuedByID{by: map[domain.TaskID]domain.Task{"2681": inBox, "2682": queuedIn("2682", "")}}
		s := &server{deps: Deps{Tasks: tasks, Machines: boxFirst{}, HeldBoxes: &heldKeeper{boxes: []domain.Box{{Key: box, Name: "setupgate", State: domain.HeldBoxRunning, Task: "2678"}}}}}
		ms, _ := boxFirst{}.Machines(context.Background())
		w := s.queuedWaits(context.Background(), ms, []domain.Task{queuedIn("2682", "")})["2682"]
		if w.Kind != "" || len(w.Tasks) != 0 {
			t.Errorf("the Box task holds %d slots: wait of 2682 = %+v, want none, as the host's pass leaves the Box task out and starts 2682", slots, w)
		}
	}
}

func TestATaskInAnAsleepBoxThatWakesNextPassShowsNoWait(t *testing.T) {
	const box domain.TaskID = "box-1"
	tasks := queuedByID{by: map[domain.TaskID]domain.Task{"2680": queuedIn("2680", ""), "2681": queuedIn("2681", box)}}
	s := &server{deps: Deps{Tasks: tasks, Machines: queueOfThree{}, HeldBoxes: &heldKeeper{boxes: []domain.Box{{Key: box, Name: "setupgate", State: domain.HeldBoxAsleep}}}}}
	in := queuedIn("2681", box)
	if v := s.waitsFor(context.Background(), in); v != nil {
		t.Errorf("the task page says %q, want no wait: the Box takes the task on the next pass, not the host's queue", v.Line())
	}
	rows := make([]rowView, 1)
	s.markBehind(context.Background(), []domain.TaskListing{{Task: in}}, rows)
	if rows[0].Wait != "" {
		t.Errorf("the list tags the row %q, want no tag", rows[0].Wait)
	}
}
