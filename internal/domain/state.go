// Package domain holds tasks, task specs and the task state machine. It does no input or output.
package domain

import (
	"errors"
	"fmt"
)

// State is where a task is in its life. The zero value is no state, so a stored state must be parsed.
type State uint8

const (
	Queued State = iota + 1
	Starting
	Running
	// Waiting is a running task whose agent asked a person, or waits for the tasks it started. It keeps its session, and
	// Task.HoldsNoSlot says whether it gave up its slot.
	Waiting
	Delivering
	Done
	Failed
	// Unanswered is a task whose ask expired before anybody answered it.
	Unanswered
	Superseded
	Cancelled
)

// Live is true while a task still holds, or waits for, a slot.
func (s State) Live() bool {
	return s == Queued || s == Starting || s == Running || s == Waiting || s == Delivering
}

// NotStarted is true while a task is queued or starting: it has no desk yet, so no agent or Box to reach.
func (s State) NotStarted() bool { return s == Queued || s == Starting }

// HasSession is true while the task's agent runs in its desk: running, or waiting with an answer owed and its agent
// free to carry on.
func (s State) HasSession() bool {
	return s == Running || s == Waiting
}

var ErrUnknownState = errors.New("unknown task state")

var stateNames = map[State]string{
	Queued:     "queued",
	Starting:   "starting",
	Running:    "running",
	Waiting:    "waiting",
	Delivering: "delivering",
	Done:       "done",
	Failed:     "failed",
	Unanswered: "unanswered",
	Superseded: "superseded",
	Cancelled:  "cancelled",
}

func (s State) String() string {
	if name, ok := stateNames[s]; ok {
		return name
	}
	return fmt.Sprintf("State(%d)", uint8(s))
}

func ParseState(text string) (State, error) {
	for s, name := range stateNames {
		if name == text {
			return s, nil
		}
	}
	return 0, fmt.Errorf("%w: %q", ErrUnknownState, text)
}

func (s State) MarshalText() ([]byte, error) {
	name, ok := stateNames[s]
	if !ok {
		return nil, fmt.Errorf("%w: %d", ErrUnknownState, uint8(s))
	}
	return []byte(name), nil
}

func (s *State) UnmarshalText(text []byte) error {
	parsed, err := ParseState(string(text))
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}
