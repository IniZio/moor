package domain

import (
	"strings"
)

// Awaits is what a waiting task waits for.
type Awaits string

const (
	// AwaitsPerson is a task whose agent asked a person. It is the zero value, as every task waited for a person before a
	// task could wait for the tasks it started.
	AwaitsPerson Awaits = ""
	// AwaitsStarted is a task that waits for every task it started to end. It holds no slot on its machine, and its Boxes
	// stop with their files kept, while its desk stays.
	AwaitsStarted Awaits = "started"
)

// WaitsForStarted tells a task that waits for the tasks it started to end.
func (t Task) WaitsForStarted() bool { return t.State == Waiting && t.Awaits == AwaitsStarted }

// WaitsForPerson tells a task that waits for a person's answer.
func (t Task) WaitsForPerson() bool { return t.State == Waiting && t.Awaits == AwaitsPerson }

// BoxesStop tells a task whose machine stops its Boxes, keeping their files: a done task, kept for its keep window, and
// one that waits for the tasks it started. Its next command starts a Box again.
func (t Task) BoxesStop() bool { return t.State == Done || t.WaitsForStarted() }

// StartsEndedPrefix starts the line typed into a task's terminal once every task it started has ended, and the answer
// of a wait for tasks that had all ended already.
const StartsEndedPrefix = "moor: the tasks this task started have ended:"

// StartsEndedLine is how the tasks a task started came out, as the one line typed into its terminal, and whether every one
// of them has ended. results holds the newest standing result of each that published one. A task that started none has
// nothing to wait for.
func StartsEndedLine(started []Task, results map[TaskID]ResultVersion) (string, bool) {
	parts := make([]string, 0, len(started))
	for _, t := range started {
		if t.State.Live() {
			return "", false
		}
		parts = append(parts, endedPart(t, results))
	}
	if len(parts) == 0 {
		return StartsEndedPrefix + " none, as this task started no task.", true
	}
	return StartsEndedPrefix + " " + TypedLine(strings.Join(parts, "; ")) + ".", true
}

// endedPart is one started task in the line: its saved task's name, number and end, and its result's line and address.
func endedPart(t Task, results map[TaskID]ResultVersion) string {
	name := "task"
	if t.Spec != nil {
		name = string(t.Spec.Name)
	}
	out := name + " #" + string(t.ID) + " " + t.State.String()
	if t.Failure != "" {
		out += " (" + FirstLine(t.Failure) + ")"
	}
	r, ok := results[t.ID]
	if !ok {
		return out + ", no result published"
	}
	return out + ", result: " + FirstLine(r.Line) + " " + r.EntryURL
}

// NewestStanding is the newest result version a later one did not withdraw, false when there is none.
func NewestStanding(vs []ResultVersion) (ResultVersion, bool) {
	for i := len(vs) - 1; i >= 0; i-- {
		if vs[i].WithdrawnBy == 0 {
			return vs[i], true
		}
	}
	return ResultVersion{}, false
}
