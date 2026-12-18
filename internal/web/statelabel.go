package web

import (
	"unicode"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// stateLabel is the state as the page says it: a task stopped for any cause is Stopped, and every other state its own
// name.
func stateLabel(t domain.Task) string {
	if t.State.Group() == domain.GroupCancelled {
		return pills[domain.GroupCancelled].Word
	}
	return stateName(t.State)
}

func stateName(s domain.State) string {
	name := []rune(s.String())
	name[0] = unicode.ToUpper(name[0])
	return string(name)
}

// stopLines are the last Activity line of a task stopped for a cause other than a person's Stop.
var stopLines = map[stopCause]string{
	stopReplaced: "Stopped: replaced by a newer run",
	stopRevoked:  "Stopped: machine revoked",
}

// stopRow is the Activity line that says why a task stopped, nil when a person stopped it, since the part it stopped in
// says that already.
func (v runView) stopRow() *ledgerRow {
	name, ok := stopLines[v.Stop]
	if !ok {
		return nil
	}
	return &ledgerRow{Part: "end", Step: stepView{Name: name, Mark: domain.GroupCancelled, At: v.StopAt, Log: []string{name + "."}}}
}

// markStop reads why the task stopped and when, and the revision of the task that replaced it.
func (v *runView) markStop(t domain.Task, tl *timeline) {
	v.Stop, v.StopAt = tl.stopped(), clockAt(t.EndedAt)
	if v.Stop == stopReplaced {
		v.replacedRev, _ = task.SupersededBy(tl.endReason)
	}
}
