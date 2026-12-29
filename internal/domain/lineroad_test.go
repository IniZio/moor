package domain

import (
	"testing"
	"time"
)

// LineRoad's table: where a line to a task goes, by its state and what it waits for. An idle thread's task that holds its
// slot takes the line typed. One that gave its slot up holds the line until the slot is back, as an answer waits then.
func TestALineGoesByTheRoadOfItsTasksState(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		t    Task
		want LineRoad
	}{
		{"queued", Task{State: Queued}, LineHeld},
		{"starting", Task{State: Starting}, LineHeld},
		{"running", Task{State: Running}, LineTyped},
		{"waiting for a person", Task{State: Waiting}, LineTyped},
		{"parked waiting for a person", Task{State: Waiting, Awaits: AwaitsParked}, LineHeld},
		{"parked, its slot asked", Task{State: Waiting, Awaits: AwaitsSlotAsked}, LineHeld},
		{"waiting for the tasks it started", Task{State: Waiting, Awaits: AwaitsStarted}, LineTyped},
		{"idle", Task{State: Waiting, Awaits: AwaitsIdle, InThread: true}, LineTyped},
		{"idle and parked", Task{State: Waiting, Awaits: AwaitsIdleParked, InThread: true}, LineHeld},
		{"woken, waiting for its slot", Task{State: Waiting, Awaits: AwaitsWoken, InThread: true}, LineHeld},
		{"answered, waiting for its slot", Task{State: Waiting, Awaits: AwaitsSlot}, LineHeld},
		{"done and kept", Task{State: Done, EndedAt: now, KeepUntil: now.Add(time.Hour)}, LineHeld},
		{"done, containers gone", Task{State: Done, EndedAt: now.Add(-2 * time.Hour), KeepUntil: now.Add(-time.Hour)}, LineReopens},
		{"cancelled", Task{State: Cancelled}, LineRefused},
	}
	for _, c := range cases {
		if got := c.t.LineRoad(now, false); got != c.want {
			t.Errorf("%s: road %d, want %d", c.name, got, c.want)
		}
	}
}
