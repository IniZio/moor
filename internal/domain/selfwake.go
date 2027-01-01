package domain

import "fmt"

// SelfWake is how far a task that gave up its slot went in taking it back by itself, with no person's input, since a
// person's last input to it: a message, an answer, a start or a reopen. A task takes its slot back by itself once per
// input. A later ask of its own leaves it parked until a person writes to it, so a session that keeps waking itself, such as
// on a background command that fails once its Box stops, cannot hold a slot without end.
type SelfWake string

const (
	// SelfWakeLeft is a task that has not asked for its slot by itself since a person's last input.
	SelfWakeLeft SelfWake = ""
	// SelfWakeTaken is a task that asked for its slot by itself since a person's last input, as its agent began a turn or
	// called for a Box. While it wants its slot, the ask is its own.
	SelfWakeTaken SelfWake = "taken"
	// SelfWakeTurnEnded is a task whose own ask for its slot outlived the turn that asked: the slot, when it comes, is
	// given straight back, and the task's one slot-back by itself is not spent. A turn its agent begins again first takes
	// the ask as its own.
	SelfWakeTurnEnded SelfWake = "turn-ended"
	// SelfWakeRefused is a task that took its slot back by itself and then asked again, which left it parked with a row
	// that says so. Later asks of its own write none.
	SelfWakeRefused SelfWake = "refused"
)

// SelfAsked tells a task whose ask for its slot is its own, with no person's input since.
func (t Task) SelfAsked() bool {
	return t.WantsSlot() && (t.SelfWake == SelfWakeTaken || t.SelfWake == SelfWakeTurnEnded)
}

// selfAskedFrom is the wait a task that gave up its slot left when it asked for the slot by itself.
var selfAskedFrom = map[Awaits]Awaits{AwaitsSlotAsked: AwaitsParked, AwaitsWoken: AwaitsIdleParked}

// Withdrawn is the wait a task's own ask for its slot left, which it goes back to when the ask is withdrawn.
func (a Awaits) Withdrawn() Awaits {
	if w, ok := selfAskedFrom[a]; ok {
		return w
	}
	return a
}

// PhaseSlotRefused says a task that took its slot back by itself asked for it again, and stays parked.
const PhaseSlotRefused = "slot refused"

// StaysParked is the detail of the PhaseSlotRefused row.
const StaysParked = "its agent began a turn by itself; the task stays parked until a person writes to it"

// AnswerSentAgain is the detail of the PhaseSlotAsked row of a task that gave up its slot when a person sent an answer
// to it again.
const AnswerSentAgain = "a person sent an answer again"

// PhaseSlotWithdrawn says a task's own ask for its slot was withdrawn, as the turn that asked ended before the slot came.
const PhaseSlotWithdrawn = "slot ask withdrawn"

// TurnEndedFirst is the detail of the PhaseSlotWithdrawn row.
const TurnEndedFirst = "its agent's turn ended before the slot came"

// ErrParkedUntilReply refuses a Box to a task that took its slot back by itself once since a person's last input.
var ErrParkedUntilReply = fmt.Errorf("%w: this task is parked until a person writes to it: say so in the thread with the reply tool, and end your turn", ErrRefused)
