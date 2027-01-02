package domain

import (
	"encoding/json"
	"time"
)

// BoxState is where a task's Box is. A task that has no Box yet has no KindBox row, so none is a missing row and
// not a value of this type.
type BoxState string

const (
	BoxStarting BoxState = "starting"
	BoxReady    BoxState = "ready"
	BoxStopped  BoxState = "stopped"
	BoxFailed   BoxState = "failed"
	// BoxAsleep is a Box that is paused with its processes and memory kept, which a wake brings back as it was.
	BoxAsleep BoxState = "asleep"
	// BoxQueued is a Box whose start waits for a free slot of its host, and goes on by itself once there is one.
	BoxQueued BoxState = "queued"
)

// Valid tells whether s is one of the states a row can carry.
func (s BoxState) Valid() bool {
	switch s {
	case BoxStarting, BoxReady, BoxStopped, BoxAsleep, BoxFailed, BoxQueued:
		return true
	}
	return false
}

// Made tells whether a Box in state s has run in the task before, so a start of it is a restart and not a new Box.
func (s BoxState) Made() bool { return s == BoxReady || s == BoxStopped || s == BoxAsleep }

// NamedBox is one Box of a task as its rows tell it: its last state and the detail of the row that set it.
type NamedBox struct {
	Name   BoxName
	State  BoxState
	Detail string
	// Fresh is set on a starting Box whose start was of a fresh Box.
	Fresh bool
	// Since is when a queued Box began to wait, and WasMade whether it ran in the task before that.
	Since   time.Time
	WasMade bool
}

// Before is the state a start of b goes on from: a queued Box that ran before is stopped, and another was never made.
func (b NamedBox) Before() BoxState {
	switch {
	case b.State != BoxQueued:
		return b.State
	case b.WasMade:
		return BoxStopped
	}
	return ""
}

// BoxStatesOf folds the rows of a task, oldest first, to the state of each Box, in the order the Boxes first appear.
// A reopen note starts the fold afresh: a reopened run starts in new containers, so it has no Box until it starts one.
// A row with no name is about MainBox. A KindBox row with no state is one from before states: only a Box that was
// recreated wrote one, so the Box ran, and it reads as ready. A row that does not parse, or names a state or a
// Box name this build does not take, is skipped.
func BoxStatesOf(rows []EventRow) []NamedBox {
	var out []NamedBox
	for _, r := range rows {
		if reopens(r) {
			out = nil
			continue
		}
		b, ok := boxOfRow(r)
		if !ok {
			continue
		}
		if i := indexOfBox(out, b.Name); i >= 0 {
			out[i] = b.after(out[i])
		} else {
			out = append(out, b)
		}
	}
	return out
}

// after is b as the row that follows was: a wait told again began when it was first told.
func (b NamedBox) after(was NamedBox) NamedBox {
	if b.State != BoxQueued {
		return b
	}
	b.WasMade = was.Before().Made()
	if was.State == BoxQueued {
		b.Since = was.Since
	}
	return b
}

func reopens(r EventRow) bool {
	var n NoteData
	if r.Kind != KindNote || json.Unmarshal(r.Data, &n) != nil {
		return false
	}
	phase, _ := NotePhase(n.Text)
	return phase == PhaseReopened
}

func boxOfRow(r EventRow) (NamedBox, bool) {
	var d BoxData
	if r.Kind != KindBox || json.Unmarshal(r.Data, &d) != nil {
		return NamedBox{}, false
	}
	if d.State == "" {
		d.State = BoxReady
	}
	name, err := ParseBoxName(d.Name)
	if err != nil || !d.State.Valid() {
		return NamedBox{}, false
	}
	b := NamedBox{Name: name, State: d.State, Detail: d.Detail, Fresh: d.Fresh}
	if b.State == BoxQueued {
		b.Since = r.At
	}
	return b, true
}

func indexOfBox(boxes []NamedBox, name BoxName) int {
	for i, b := range boxes {
		if b.Name == name {
			return i
		}
	}
	return -1
}

// ScreenPart is the last part of the address of a task's Screen tab.
const ScreenPart = "screen"

// ScreenPath is the address of a task's Screen tab, which opens on its first Box. id is the task's id as an address
// writes it.
func ScreenPath(id string) string { return "/tasks/" + id + "/" + ScreenPart }

// ScreenShown says whether the Screen tab of t shows, as the task page decides it: t lives, and has a Box or has not
// started. A task that has not started needs no read, and any other live one reads its Box rows through boxRows.
func ScreenShown(t Task, boxRows func() ([]EventRow, error)) (bool, error) {
	if !t.State.Live() {
		return false, nil
	}
	if t.State.NotStarted() {
		return true, nil
	}
	rows, err := boxRows()
	if err != nil {
		return false, err
	}
	return len(BoxStatesOf(rows)) > 0, nil
}

// BoxStateOf is the state of the task's MainBox, as BoxStatesOf folds it. It is false when no row says anything of it.
func BoxStateOf(rows []EventRow) (BoxState, bool) {
	boxes := BoxStatesOf(rows)
	if i := indexOfBox(boxes, MainBox); i >= 0 {
		return boxes[i].State, true
	}
	return "", false
}
