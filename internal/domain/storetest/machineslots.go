package storetest

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func machineSlots(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	joined(t, s, "m2", "host-b")
	if m := machine(t, s, "m1"); m.Slots != 0 {
		t.Fatalf("a machine no link noted has %d slots, want 0", m.Slots)
	}
	must(t, s.NoteSlots(ctx, "m1", 3))
	if m := machine(t, s, "m1"); m.Slots != 3 {
		t.Errorf("Machine reads %d slots, want the 3 noted", m.Slots)
	}
	all, err := s.Machines(ctx)
	if err != nil || len(all) != 2 || all[0].Slots != 3 || all[1].Slots != 0 {
		t.Errorf("Machines read %+v, %v; want m1 at 3 slots and m2, which no link noted, at 0", all, err)
	}
	must(t, s.NoteSlots(ctx, "m1", 5))
	if m := machine(t, s, "m1"); m.Slots != 5 {
		t.Errorf("after a link with 5 slots the row says %d", m.Slots)
	}
}

// slotsHeld is the tasks a machine counts as running: a running task counts once however many Boxes it holds, and a task
// that waits for the tasks it started counts as waiting, and a queued one as neither.
func slotsHeld(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	if m := machine(t, s, "m1"); m.Running != 0 {
		t.Fatalf("a machine with no task runs %d tasks, want 0", m.Running)
	}
	save := func(task domain.Task) {
		t.Helper()
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	two, one := onMachine("r2", domain.Running, "m1", 1), onMachine("r1", domain.Running, "m1", 2)
	two.Boxes, one.Boxes = 2, 0
	save(two)
	save(one)
	if m := machine(t, s, "m1"); m.Running != 2 {
		t.Fatalf("a running task of 2 Boxes and one whose Boxes is 0: %d tasks run, want 2", m.Running)
	}
	starter, queued := onMachine("p1", domain.Waiting, "m1", 3), onMachine("q1", domain.Queued, "m1", 4)
	starter.Awaits, starter.Boxes, queued.Boxes = domain.AwaitsStarted, 4, 5
	save(starter)
	save(queued)
	m := machine(t, s, "m1")
	if m.Running != 2 || m.Waiting != 1 {
		t.Errorf("with a task that waits for the tasks it started and a queued one: %d tasks run, %d wait; want 2 and 1", m.Running, m.Waiting)
	}
}

func slotsSet(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	must(t, s.NoteSlots(ctx, "m1", 1))
	if m := machine(t, s, "m1"); m.SlotsSet != nil || m.SlotCount() != 1 {
		t.Fatalf("a host no person set reads set %v, %d slots, want none and the runner's 1", m.SlotsSet, m.SlotCount())
	}
	three := 3
	must(t, s.SetMachineSlots(ctx, "m1", &three))
	must(t, s.NoteSlots(ctx, "m1", 2))
	if m := machine(t, s, "m1"); m.SlotsSet == nil || *m.SlotsSet != 3 || m.Slots != 2 || m.SlotCount() != 3 {
		t.Errorf("after a person set 3 and a link reported 2 the row reads set %v, reported %d, %d slots, want 3, 2, 3", m.SlotsSet, m.Slots, m.SlotCount())
	}
	must(t, s.SetMachineSlots(ctx, "m1", nil))
	if m := machine(t, s, "m1"); m.SlotsSet != nil || m.SlotCount() != 2 {
		t.Errorf("after the number was cleared the row reads set %v, %d slots, want none and the runner's 2", m.SlotsSet, m.SlotCount())
	}
	if err := s.SetMachineSlots(ctx, "nobody", &three); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("setting the slots of a host that is not there gave %v, want not found", err)
	}
}

func startsWaitCounted(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	starter := onMachine("p1", domain.Waiting, "m1", 1)
	starter.Awaits = domain.AwaitsStarted
	for _, task := range []domain.Task{starter, onMachine("r1", domain.Running, "m1", 2)} {
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.Machine(ctx, "m1")
	if err != nil || m.Running != 1 || m.Waiting != 1 || m.Unfinished() != 2 {
		t.Errorf("m1 runs %d and waits on %d, %v; want 1 and 1", m.Running, m.Waiting, err)
	}
	all, err := s.Machines(ctx)
	if err != nil || len(all) != 1 || all[0].Waiting != 1 {
		t.Errorf("machines %+v, %v; want m1 with one waiting task", all, err)
	}
}
