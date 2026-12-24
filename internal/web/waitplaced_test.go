package web

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// stored is a machine that is live, with the room its link stored.
func stored(id, name string, room domain.Room) domain.Machine {
	return domain.Machine{ID: domain.RunnerID(id), Name: name, PubKey: []byte{1}, Holder: "r1", HeardAt: time.Now(), Room: &room}
}

// weigh is a queued task as machine id weighs it, as the portal's wiring does: a runner of protocol 7 or less is too old for a
// task that keeps a work tree per repository.
func weigh(t domain.Task, ahead domain.TaskID, id domain.RunnerID, room domain.Room) domain.PlaceTask {
	p := domain.PlaceTask{ID: t.ID, Slots: t.Slots(), BehindRun: ahead}
	if t.Prepare != nil {
		p.Prepares = t.Prepare.Machine
	}
	if room.Proto < 8 {
		p.Lacks = fmt.Sprintf("%s's runner speaks protocol %d; this task keeps a work tree per repository, which needs 8", id, room.Proto)
	}
	return p
}

// placedTasks is the tasks of a queue by id, and the run ahead of those that wait behind one.
type placedTasks struct {
	TaskReader
	tasks map[domain.TaskID]domain.Task
	ahead map[domain.TaskID]domain.Task
}

func (l placedTasks) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	if t, ok := l.tasks[id]; ok {
		return t, nil
	}
	return domain.Task{}, domain.ErrNotFound
}

func (l placedTasks) RunAhead(_ context.Context, t domain.Task) (domain.Task, bool, error) {
	a, ok := l.ahead[t.ID]
	return a, ok, nil
}

// roomy is machines as the machine service reads them, and a queue.
type roomy struct {
	noMachines
	ms    []domain.Machine
	queue []domain.QueuedTask
}

func (r roomy) Machines(context.Context) ([]domain.Machine, error) { return r.ms, nil }
func (r roomy) Queue(context.Context) ([]domain.QueuedTask, error) { return r.queue, nil }

func queuedBoxes(id domain.TaskID, boxes int) domain.Task {
	t := mapRun(id, domain.Queued)
	t.Boxes = boxes
	return t
}

func placedServer(m roomy, tasks ...domain.Task) *server {
	l := placedTasks{tasks: map[domain.TaskID]domain.Task{}, ahead: map[domain.TaskID]domain.Task{}}
	for _, t := range tasks {
		l.tasks[t.ID] = t
	}
	return &server{deps: Deps{Tasks: l, Machines: m, PlaceTaskOf: weigh}}
}

// wantWait checks the card, the JSON line, the tasks and the row tail of the wait of the queued task t.
type waitWant struct {
	kind  domain.WaitKind
	line  string
	tasks []string
	tail  string
}

func wantWait(t *testing.T, s *server, task domain.Task, want waitWant) *waitView {
	t.Helper()
	kind, line, tasks, tail := want.kind, want.line, want.tasks, want.tail
	v := s.waitsFor(context.Background(), task)
	if v == nil || v.Kind != kind {
		t.Fatalf("task %s waits %+v, want %s", task.ID, v, kind)
	}
	j := jsonWaitingOf(v)
	if j.Reason != string(kind) || j.Text != line || !reflect.DeepEqual(j.Tasks, tasks) {
		t.Errorf("task %s: JSON %+v, want %s %q %v", task.ID, j, kind, line, tasks)
	}
	if got := waitTag(v); got != tail {
		t.Errorf("task %s: tag %q, want %q", task.ID, got, tail)
	}
	rows := make([]rowView, 1)
	s.markWaits(context.Background(), []domain.TaskListing{{Task: task}}, rows)
	if rows[0].Wait != tail {
		t.Errorf("task %s: row tail %q, want %q", task.ID, rows[0].Wait, tail)
	}
	return v
}

func TestAQueuedTaskNoMachineIsBigEnoughForSaysItWaitsForABiggerMachine(t *testing.T) {
	big := queuedBoxes("20", 4)
	s := placedServer(roomy{ms: []domain.Machine{stored("m1", "builder-1", domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"7"}, Proto: 9})}}, big)
	v := wantWait(t, s, big, waitWant{domain.WaitMachineSmall, "Queued for a bigger machine. No linked machine has 4 slots. builder-1 has 3.", []string{}, "queued for a bigger machine"})
	if v.Waits != "Queued for a bigger machine." || v.Head != "No linked machine has 4 slots." || v.More != "builder-1 has 3." {
		t.Errorf("card %q, %q, %q", v.Waits, v.Head, v.More)
	}
	wantCard(t, v, "No linked machine has 4 slots.", "builder-1 has 3.")
}

func TestAQueuedTaskThatPreparesAnotherMachineNamesItAndSaysItIsNotLinked(t *testing.T) {
	prep := queuedBoxes("20", 0)
	prep.Prepare = &domain.Prepare{Machine: "builder-2"}
	s := placedServer(roomy{ms: []domain.Machine{stored("m1", "builder-1", domain.Room{Slots: 3, Free: 3, Proto: 9})}}, prep)
	v := wantWait(t, s, prep, waitWant{domain.WaitOtherMachine, "Queued for builder-2. This task prepares builder-2, which is not linked.", []string{}, "queued for a machine"})
	if v.Waits != "Queued for builder-2." || v.Head != "This task prepares builder-2, which is not linked." || v.More != "" {
		t.Errorf("card %q, %q, %q", v.Waits, v.Head, v.More)
	}
}

func TestAQueuedTaskNoRunnerIsNewEnoughForSaysItWaitsForANewerRunnerAndWhy(t *testing.T) {
	task := queuedBoxes("20", 0)
	s := placedServer(roomy{ms: []domain.Machine{stored("m1", "builder-1", domain.Room{Slots: 3, Free: 3, Proto: 7})}}, task)
	why := "m1's runner speaks protocol 7; this task keeps a work tree per repository, which needs 8"
	v := wantWait(t, s, task, waitWant{domain.WaitRunnerOld, "Queued for a newer runner. " + why, []string{}, "queued for a newer runner"})
	if v.Waits != "Queued for a newer runner." || v.Head != why || v.More != "" {
		t.Errorf("card %q, %q, %q", v.Waits, v.Head, v.More)
	}
}

func TestAQueuedTaskBehindATaskThatWakesFirstNamesItAndSaysItCarriesOn(t *testing.T) {
	task := queuedBoxes("20", 1)
	wake := domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"2050"}, Wake: &domain.QueuedTask{ID: "2062", Slots: 2}, Proto: 9}
	s := placedServer(roomy{ms: []domain.Machine{stored("m1", "builder-1", wake)}}, task)
	more := "It carries on first, when a slot is free."
	v := wantWait(t, s, task, waitWant{domain.WaitBehindWake, "Queued behind #2062. " + more, []string{"2062"}, "queued behind #2062"})
	if v.Waits != "Queued behind #2062." || v.Head != "Queued behind" || v.More != more {
		t.Errorf("card %q, %q, %q", v.Waits, v.Head, v.More)
	}
	wantCard(t, v, "Queued behind <a", `href="/tasks/2062">#2062</a>.`, more)
}

func TestAQueuedTaskBehindTwoTasksThatWakeFirstNamesBoth(t *testing.T) {
	task := queuedBoxes("20", 1)
	room := func(wake domain.TaskID) domain.Room {
		return domain.Room{Slots: 3, Free: 1, Wake: &domain.QueuedTask{ID: wake, Slots: 2}, Proto: 9}
	}
	s := placedServer(roomy{ms: []domain.Machine{stored("m1", "builder-1", room("2070")), stored("m2", "builder-2", room("2062"))}}, task)
	wantWait(t, s, task, waitWant{domain.WaitBehindWake, "Queued behind #2062, #2070. They carry on first, when a slot is free.", []string{"2062", "2070"}, "queued behind #2062, #2070"})
}

func TestAQueuedTaskABusyMachineAndAnUpdatingOneHoldBackSaysTheUpdateAndWhoIsFull(t *testing.T) {
	task := queuedBoxes("20", 1)
	updating := stored("m1", "builder-1", domain.Room{Slots: 3, Free: 3, Updating: true, Proto: 9})
	updating.Update = domain.MachineUpdate{State: domain.UpdateUpdating, Build: "1.0.0-nightly.9"}
	full := stored("m2", "builder-2", domain.Room{Slots: 3, Free: 0, Holders: []domain.TaskID{"7"}, Proto: 9})
	s := placedServer(roomy{ms: []domain.Machine{updating, full}}, task)
	v := s.waitsFor(context.Background(), task)
	want := "builder-1 is updating to 1.0.0-nightly.9. builder-2 is full. This task starts on the first machine free."
	if v == nil || v.Kind != domain.WaitUpdating || v.Head != want {
		t.Errorf("the page says %+v, want the update first, then who is full", v)
	}
}

func TestAQueuedTaskALiveMachineWouldStartOrHasNoRoomForIsPlainQueued(t *testing.T) {
	task := queuedBoxes("20", 1)
	room := domain.Room{Slots: 3, Free: 3, Proto: 9}
	noRoom := domain.Machine{ID: "m2", PubKey: []byte{1}, Holder: "r1", HeardAt: time.Now()}
	full := stored("m3", "builder-3", domain.Room{Slots: 3, Free: 0, Holders: []domain.TaskID{"7"}, Proto: 9})
	for name, ms := range map[string][]domain.Machine{
		"one that would start it":               {stored("m1", "builder-1", room)},
		"one that would start it beside a full": {stored("m1", "builder-1", room), full},
		"one with no room":                      {noRoom},
	} {
		s := placedServer(roomy{ms: ms}, task)
		if v := s.waitsFor(context.Background(), task); v != nil {
			t.Errorf("%s: the page says %+v, want plain queued", name, v)
		}
		rows := make([]rowView, 1)
		s.markWaits(context.Background(), []domain.TaskListing{{Task: task}}, rows)
		if rows[0].Wait != "" {
			t.Errorf("%s: row tail %q, want none", name, rows[0].Wait)
		}
	}
}

// The tasks ahead are those the machine would walk: a task too big for it, or one that waits behind a run, is left out.
func TestTheTasksAheadThatAMachineWouldSkipDoNotHoldAQueuedTaskBack(t *testing.T) {
	big, small := queuedBoxes("18", 4), queuedBoxes("20", 1)
	behind := mapStartedBy("1")
	behind.ID, behind.Boxes = "19", 3
	one := stored("m1", "builder-1", domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"7"}, Proto: 9})
	m := roomy{ms: []domain.Machine{one}, queue: []domain.QueuedTask{{ID: "18", Slots: 4}, {ID: "19", Slots: 3}, {ID: "20", Slots: 1}}}
	s := placedServer(m, big, behind, small)
	s.deps.Tasks.(placedTasks).ahead["19"] = domain.Task{ID: "17", Spec: &domain.Spec{Name: "Project map"}}
	if v := s.waitsFor(context.Background(), small); v != nil {
		t.Errorf("the page says %+v, want plain queued: the machine starts it past the two it skips", v)
	}
	taken := queuedBoxes("21", 2)
	s = placedServer(roomy{ms: m.ms, queue: append(m.queue, domain.QueuedTask{ID: "21", Slots: 2})}, big, behind, small, taken)
	s.deps.Tasks.(placedTasks).ahead["19"] = domain.Task{ID: "17", Spec: &domain.Spec{Name: "Project map"}}
	if v := s.waitsFor(context.Background(), taken); v == nil || v.Kind != domain.WaitSlotsTaken || !reflect.DeepEqual(v.Tasks, []string{"7", "20"}) {
		t.Errorf("a task of 2 behind the one of 1 that takes the free slot: %+v, want slots taken by 7 and 20", v)
	}
}

func TestAQueuedTaskSaysWhatAnotherMachineGivesWhenOneLiveMachineHasNoRoom(t *testing.T) {
	task := queuedBoxes("20", 1)
	noRoom := domain.Machine{ID: "m2", PubKey: []byte{1}, Holder: "r1", HeardAt: time.Now()}
	full := stored("m3", "builder-3", domain.Room{Slots: 3, Free: 0, Holders: []domain.TaskID{"7"}, Proto: 9})
	s := placedServer(roomy{ms: []domain.Machine{noRoom, full}}, task)
	wantWait(t, s, task, waitWant{domain.WaitSlotsTaken, "Queued for a free slot. Every machine's slots are taken by #7.", []string{"7"}, "queued for a free slot"})
}
