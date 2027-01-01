package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// what is what a task waiting for a waits for, as a refusal names it.
func (a Awaits) what() string {
	if k := a.kind(); k != AwaitsPerson {
		return waitWords[k]
	}
	return "a person"
}

// waitWords name what each wait that is not for a person waits for.
var waitWords = map[Awaits]string{AwaitsStarted: "the tasks it started", AwaitsIdle: "a message"}

// kinds are the waits that are not a wait for a person, by each stage of them.
var kinds = map[Awaits]Awaits{AwaitsStarted: AwaitsStarted, AwaitsIdle: AwaitsIdle, AwaitsIdleParked: AwaitsIdle, AwaitsWoken: AwaitsIdle}

// kind is the wait a belongs to: every stage of a wait for a person takes the signals of that wait, as every stage of an
// idle wait takes those of an idle one.
func (a Awaits) kind() Awaits {
	if k, ok := kinds[a]; ok {
		return k
	}
	return AwaitsPerson
}

// waitSignals is the signals of one kind of wait. A waiting task takes one only while it waits for that, so an answer
// cannot end a wait for the tasks it started, nor their end a wait for a person: only the wake, which checks for a free
// slot, or an end takes a task out of a wait for the tasks it started.
var waitSignals = map[Signal]Awaits{
	Asked: AwaitsPerson, Answered: AwaitsPerson, AskExpired: AwaitsPerson, Published: AwaitsPerson, StartsEnded: AwaitsStarted, Steered: AwaitsIdle, TurnEnded: AwaitsIdle,
}

// Takes tells whether t takes signal on at all: a waiting task takes no signal of a wait other than its own.
func (t Task) Takes(on Signal) bool {
	w, ok := waitSignals[on]
	return t.State != Waiting || !ok || w == t.Awaits.kind()
}

// NextOn gives the state t moves to on a signal, as Next does, once t takes it at all.
func (t Task) NextOn(flow Flow, on Signal) (State, error) {
	if !t.Takes(on) {
		return t.State, fmt.Errorf("%w: %s on a task that waits for %s", ErrRefused, on, t.Awaits.what())
	}
	return Next(flow, t.State, on)
}

// ErrNobodyDecides is what a proposal's save answers when it would open an ask that reaches nobody who decides it. It is
// not a refusal of the call, so its caller words the answer.
var ErrNobodyDecides = errors.New("nobody decides this proposal")

// ErrWaitsForStarted refuses the agent of a task that waits for the tasks it started a tool, an ask or a proposal: the
// task holds no slot, so it runs nothing, and its agent should end its turn until the line of how they ended arrives.
var ErrWaitsForStarted = fmt.Errorf("%w: this task waits for the tasks it started and holds no host slot meanwhile: end your turn, and a line that starts %q arrives when they end", ErrRefused, StartsEndedPrefix)

// WaitsForStarted tells a task that waits for the tasks it started to end.
func (t Task) WaitsForStarted() bool { return t.State == Waiting && t.Awaits == AwaitsStarted }

// WaitsForPerson tells a task that waits for a person's answer, whether or not it still holds its slot.
func (t Task) WaitsForPerson() bool {
	return t.State == Waiting && t.Awaits.kind() == AwaitsPerson && t.Awaits != AwaitsSlot
}

// Idle tells a threaded task whose agent's turn ended with no question open, whether or not it still holds its slot. A
// message wakes it.
func (t Task) Idle() bool { return t.State == Waiting && t.Awaits.kind() == AwaitsIdle }

// BoxesSleep tells a task whose machine puts its Boxes to sleep, keeping everything in them: a done task, kept for its
// keep window, and one that waits and holds no slot. Getting the slot back, or box_start, wakes one.
func (t Task) BoxesSleep() bool { return t.State == Done || t.HoldsNoSlot() }

// ReasonStartsEnded is why a task that waited for the tasks it started runs again: its state row says so, and until a
// note says its line went out, it is the stored fact that the line is still owed.
const ReasonStartsEnded = "the tasks it started have ended"

// AfterWake is the rows after the newest state row of rows, when that row woke the task from its wait for the tasks it
// started; false when the newest state row is another, or none is in rows.
func AfterWake(rows []EventRow) ([]EventRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		var d StateData
		if rows[i].Kind != KindState || json.Unmarshal(rows[i].Data, &d) != nil {
			continue
		}
		return rows[i+1:], d.From == Waiting.String() && d.To == Running.String() && d.Reason == ReasonStartsEnded
	}
	return nil, false
}

// StartsEndedPrefix starts the line typed into a task's terminal once every task it started has ended, and the answer
// of a wait for tasks that had all ended already.
const StartsEndedPrefix = "moor: the tasks this task started have ended:"

// StartsEndedLineID names the line of how the tasks a task started came out, typed into run of it, so a runner types it
// once however often the wake is sent again. A later wait of the same run ends with other tasks in the line, so another id.
func StartsEndedLineID(run int64, line string) string {
	sum := sha256.Sum256([]byte(line))
	return fmt.Sprintf("starts-ended-%d-%s", run, hex.EncodeToString(sum[:8]))
}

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
