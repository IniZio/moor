package domain

import "time"

// LineRoad is where a person's line to a task goes, whatever surface it was written on: the portal, Slack or a GitHub
// mention. Every surface reads it from Task.LineRoad, so no two of them can send the same line two ways.
type LineRoad uint8

const (
	// LineHeld keeps the line for the start of a task whose agent is not up yet, which carries it to the agent, or for the
	// slot of an idle task that gave its slot up, typed once the slot is back.
	LineHeld LineRoad = iota + 1
	// LineReopens puts an ended task whose containers are gone back in the queue, the line held for that start.
	LineReopens
	// LineTyped types the line into the task's session. A done task inside its keep window still has its session, and
	// the agent's turn on the line reopens it.
	LineTyped
	// LineRefused is a task with no session to take the line: one stopped, or one that failed or went unanswered and
	// keeps its containers.
	LineRefused
)

// LineRoad is where a person's line to t goes at now. newer says a task of the same work started after t, which shortens
// its keep window.
func (t Task) LineRoad(now time.Time, newer bool) LineRoad {
	switch {
	case t.State == Queued || t.State == Starting || t.LinesWaitSlot():
		return LineHeld
	case t.ContainersGone(now, newer):
		return LineReopens
	case t.KeepsSession(now, newer):
		return LineTyped
	}
	return LineRefused
}
