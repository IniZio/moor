package domain

import "slices"

// BoxedTask is a task with the rows that tell where its Boxes are, as BoxStatesOf folds them.
type BoxedTask struct {
	Task Task
	Rows []EventRow
}

// ListedBox is one Box of the Boxes list, with the task it works in.
type ListedBox struct {
	Task Task
	Box  NamedBox
}

// SSH is the name a person types before .moor to get into the Box: t<task> for the main Box, t<task>-<name> for another.
func (b ListedBox) SSH() string {
	if b.Box.Name == MainBox {
		return "t" + string(b.Task.ID)
	}
	return "t" + string(b.Task.ID) + "-" + string(b.Box.Name)
}

// ListedBoxes are the Boxes the list shows, in the order of ts with each task's Boxes together and main first. A task
// that lives lists all its Boxes. An ended task lists only those that still run or sleep, kept for a message to wake.
// A task that was cancelled or superseded lists none.
func ListedBoxes(ts []BoxedTask) []ListedBox {
	var out []ListedBox
	for _, t := range ts {
		live, ended := t.Task.State.Live(), t.Task.Ended()
		boxes := BoxStatesOf(t.Rows)
		slices.SortStableFunc(boxes, func(a, b NamedBox) int { return boolRank(b.Name == MainBox) - boolRank(a.Name == MainBox) })
		for _, b := range boxes {
			if live || ended && (b.State == BoxReady || b.State == BoxAsleep) {
				out = append(out, ListedBox{Task: t.Task, Box: b})
			}
		}
	}
	return out
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
