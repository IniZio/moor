package domain

import "time"

// LineRoad is where a person's line to a task goes, whatever surface it was written on: the portal, Slack or a GitHub
// mention. Every surface reads it from Task.LineRoad, so no two of them can send the same line two ways.
type LineRoad uint8

const (
	// LineHeld keeps the line for the start of a task whose agent is not up yet, or for the wake of an idle task that gave
	// its slot up or a done one inside its keep window, which its machine types the line after.
	LineHeld LineRoad = iota + 1
	// LineReopens puts an ended task whose containers are gone back in the queue, the line held for that start.
	LineReopens
	// LineTyped types the line into the session of a live task.
	LineTyped
	// LineRefused is a task with no session to take the line: one stopped, or one that failed or went unanswered and
	// keeps its containers.
	LineRefused
)

// LineRoad is where a person's line to t goes at now. newer says a task of the same work started after t, which shortens
// its keep window.
func (t Task) LineRoad(now time.Time, newer bool) LineRoad {
	switch {
	case t.State == Queued || t.State == Starting || t.LinesWaitSlot() || t.State == Done && t.Kept(now, newer):
		return LineHeld
	case t.ContainersGone(now, newer):
		return LineReopens
	case t.State.Live():
		return LineTyped
	}
	return LineRefused
}
