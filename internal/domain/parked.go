package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	// AwaitsParked is a task that waited for a person for ParkAfter, so it gave up its slot and its Boxes stopped with
	// their files kept. Its desk stays, and an answer or a call for a Box moves it on.
	AwaitsParked Awaits = "parked"
	// AwaitsSlotAsked is a parked task that needs its slot again while an ask of it is still open.
	AwaitsSlotAsked Awaits = "slot-asked"
	// AwaitsSlot is a parked task whose asks are all answered: it runs once its machine gives it a slot again, and the
	// answers are typed then.
	AwaitsSlot Awaits = "slot"
)

// ParkAfter is how long a task waits for a person, after its agent's turn ended, before it gives up its slot. An agent
// that works on after its ask is not cut off.
const ParkAfter = 10 * time.Minute

// HoldsNoSlot tells a waiting task that is on its machine but holds no slot there, so its Boxes stay stopped.
func (t Task) HoldsNoSlot() bool { return t.State == Waiting && t.Awaits != AwaitsPerson }

// GaveUpSlot tells a task that holds no slot because a person took long to answer it.
func (t Task) GaveUpSlot() bool { return t.HoldsNoSlot() && t.Awaits != AwaitsStarted }

// Rerunnable tells an ended task that Re-run starts again with the same input.
func (t Task) Rerunnable() bool {
	return !t.State.Live() && t.DraftOf == "" && (t.Event == nil || t.Spec != nil)
}

// WantsSlot tells a task that gave up its slot and goes on once its machine has room for it.
func (t Task) WantsSlot() bool {
	return t.State == Waiting && (t.Awaits == AwaitsSlot || t.Awaits == AwaitsSlotAsked)
}

// ParkDue tells whether t has waited for a person long enough to give up its slot.
func (t Task) ParkDue(now time.Time) bool {
	return t.State == Waiting && t.Awaits == AwaitsPerson && reached(t.IdleUntil, now)
}

// SlotBackLine is typed to an agent whose task has its slot again when no answer is owed to it.
const SlotBackLine = "moor: this task has its machine slot again. Its Boxes are stopped with their files kept: box_start one before a command in it."

// ErrSlotGivenUp refuses a Box to a task that gave up its slot, which the call itself asks for again.
var ErrSlotGivenUp = fmt.Errorf("%w: this task gave up its machine slot while it waited for a person, and now waits to get it back: end your turn, and a line arrives in your terminal when it has", ErrRefused)

// SlotBackLineID names the line typed after the slot-back note at seq of run, so a runner types it once.
func SlotBackLineID(run, seq int64) string { return fmt.Sprintf("slot-back-%d-%d", run, seq) }

// SlotBackOwed is the id of the line owed since the newest slot-back note of rows, false when there is no such note or
// the line went out.
func SlotBackOwed(run int64, rows []EventRow) (string, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		var n NoteData
		if rows[i].Kind != KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		if phase, _ := NotePhase(n.Text); phase != PhaseSlotBack {
			continue
		}
		id := SlotBackLineID(run, rows[i].Seq)
		return id, !LinesOut(rows[i+1:])[id]
	}
	return "", false
}
