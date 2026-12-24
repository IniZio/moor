package storetest

import (
	"context"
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

// slotsHeld is the slots a machine's tasks hold: a task holds its Boxes, one for a task whose Boxes is 0, and a task
// that waits for the tasks it started or is queued holds none.
func slotsHeld(t *testing.T, s MachineStore) {
	ctx := context.Background()
	joined(t, s, "m1", "host-a")
	if m := machine(t, s, "m1"); m.Held != 0 || m.Running != 0 {
		t.Fatalf("a machine with no task holds %d slots for %d tasks, want 0 and 0", m.Held, m.Running)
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
	if m := machine(t, s, "m1"); m.Held != 3 || m.Running != 2 {
		t.Fatalf("a running task of 2 Boxes and one whose Boxes is 0: %d slots held by %d tasks, want 3 and 2", m.Held, m.Running)
	}
	starter, queued := onMachine("p1", domain.Waiting, "m1", 3), onMachine("q1", domain.Queued, "m1", 4)
	starter.Awaits, starter.Boxes, queued.Boxes = domain.AwaitsStarted, 4, 5
	save(starter)
	save(queued)
	m := machine(t, s, "m1")
	if m.Held != 3 || m.Running != 2 || m.Waiting != 1 {
		t.Errorf("with a task that waits for the tasks it started and a queued one: %d slots held by %d tasks, %d waiting; want 3, 2 and 1", m.Held, m.Running, m.Waiting)
	}
	all, err := s.Machines(ctx)
	if err != nil || len(all) != 1 || all[0].Held != 3 {
		t.Errorf("Machines read %+v, %v; want m1 holding 3 slots", all, err)
	}
}
