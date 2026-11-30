package domain

import "encoding/json"

// BoxState is where a task's Box is. A task that has no Box yet has no KindBox row, so none is a missing row and
// not a value of this type.
type BoxState string

const (
	BoxStarting BoxState = "starting"
	BoxReady    BoxState = "ready"
	BoxStopped  BoxState = "stopped"
	BoxFailed   BoxState = "failed"
)

// Valid tells whether s is one of the four states a row can carry.
func (s BoxState) Valid() bool {
	switch s {
	case BoxStarting, BoxReady, BoxStopped, BoxFailed:
		return true
	}
	return false
}

// BoxStateOf folds the rows of a task, oldest first, to the state of its Box. It is false when no row says anything
// of the Box. A KindBox row with no state is one from before states: only a Box that was recreated wrote one, so
// the Box ran, and it reads as ready. A row that does not parse, or names a state this build does not know, is skipped.
func BoxStateOf(rows []EventRow) (BoxState, bool) {
	var last BoxState
	for _, r := range rows {
		var d BoxData
		if r.Kind != KindBox || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if d.State == "" {
			d.State = BoxReady
		}
		if d.State.Valid() {
			last = d.State
		}
	}
	return last, last != ""
}
