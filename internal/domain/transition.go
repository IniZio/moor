package domain

import (
	"errors"
	"fmt"
	"slices"
)

// Signal is something that happened to a task and may move its state.
type Signal uint8

const (
	SlotFree Signal = iota + 1
	PartsUp
	PartFailed
	BoxRecreated
	Published
	Delivered
	PersonEnded
	SessionEnded
	TimeLimit
	Steered
	NewerRev
	Cancel
	RunnerRevoked
	// ReviewSent says the review prompt went into the session. It moves nothing: the result is accepted on the next publish.
	ReviewSent
	// PartLost says a container of a running task exited or is gone from its host.
	PartLost
	// TurnEnded says the agent of a task finished its turn.
	TurnEnded
	Asked
	Answered
	AskExpired
	// DeliveryFailed says the result could not be posted and nothing tries again: the agent is done.
	DeliveryFailed
	// WaitStarted says the agent waits for the tasks it started to end.
	WaitStarted
	// StartsEnded says every task a waiting task started has ended and the task has a slot again.
	StartsEnded
	// Reopened says a person sent a line to an ended task whose containers are gone, so it waits for a machine again.
	Reopened
)

var signalNames = map[Signal]string{
	SlotFree:      "slot free",
	PartsUp:       "parts up",
	PartFailed:    "part failed",
	BoxRecreated:  "box recreated",
	Published:     "published",
	Delivered:     "delivered",
	PersonEnded:   "person ended",
	SessionEnded:  "session ended",
	TimeLimit:     "time limit",
	Steered:       "steered",
	NewerRev:      "newer rev",
	Cancel:        "cancel",
	RunnerRevoked: "host revoked",
	ReviewSent:    "review sent",
	PartLost:      "part lost",
	TurnEnded:     "turn ended",
	Asked:         "asked",
	Answered:      "answered",
	AskExpired:    "ask expired",

	DeliveryFailed: "delivery failed",
	WaitStarted:    "wait started",
	StartsEnded:    "starts ended",
	Reopened:       "reopened",
}

func (s Signal) String() string {
	if name, ok := signalNames[s]; ok {
		return name
	}
	return fmt.Sprintf("Signal(%d)", uint8(s))
}

// Flow is what the state machine reads of a task. An event task can be superseded and cannot be ended
// by a person. One whose event can be answered is delivered before it is done. A plain task never is, and a publish
// leaves it or an event task running: its turn's end, a person or a limit ends it. A threaded task is the one
// conversation of a chat thread: a publish leaves it running, a turn's end leaves it idle, and only a person, a
// failure or a long idle ends it.
type Flow uint8

const (
	Plain Flow = iota
	Evented
	Answering
	Threaded
)

func (f Flow) String() string {
	switch f {
	case Plain:
		return "plain"
	case Evented:
		return "event"
	case Answering:
		return "event answering"
	case Threaded:
		return "thread"
	}
	return fmt.Sprintf("Flow(%d)", uint8(f))
}

var ErrRefused = errors.New("transition refused")

type rule struct {
	from State
	on   Signal
	to   State
	when func(Flow) bool
}

func always(Flow) bool        { return true }
func byEvent(f Flow) bool     { return f == Evented || f == Answering }
func byPerson(f Flow) bool    { return f == Plain || f == Threaded }
func answering(f Flow) bool   { return f == Answering }
func unanswering(f Flow) bool { return f != Answering }
func threaded(f Flow) bool    { return f == Threaded }
func unthreaded(f Flow) bool  { return f != Threaded }

// oneRun is a task that a publish leaves running and its turn's end ends: neither delivered first nor threaded.
func oneRun(f Flow) bool { return f == Plain || f == Evented }

var rules = []rule{
	{Queued, SlotFree, Starting, always},
	{Starting, PartsUp, Running, always},
	{Starting, PartFailed, Failed, always},
	{Running, BoxRecreated, Running, always},
	{Running, ReviewSent, Running, always},
	{Running, Published, Delivering, answering},
	{Delivering, Delivered, Done, answering},
	{Delivering, DeliveryFailed, Failed, answering},
	{Failed, Delivered, Done, answering},
	{Running, Published, Running, oneRun},
	{Running, Published, Running, threaded},
	{Done, Published, Delivering, answering},
	{Done, Published, Done, unanswering},
	{Waiting, Published, Waiting, unanswering},
	{Running, PersonEnded, Done, byPerson},
	{Done, Steered, Running, always},
	{Done, Reopened, Queued, always},
	{Failed, Reopened, Queued, always},
	{Unanswered, Reopened, Queued, always},
	{Running, TurnEnded, Done, unthreaded},
	{Running, TurnEnded, Waiting, threaded},
	{Waiting, Steered, Running, threaded},
	{Waiting, TurnEnded, Done, threaded},
	{Running, Asked, Waiting, always},
	{Done, Asked, Waiting, always},
	{Waiting, Answered, Running, always},
	{Waiting, AskExpired, Unanswered, always},
	{Waiting, BoxRecreated, Waiting, always},
	{Waiting, PersonEnded, Done, byPerson},
	{Waiting, SessionEnded, Failed, always},
	{Waiting, PartLost, Failed, always},
	{Waiting, RunnerRevoked, Failed, always},
	{Waiting, NewerRev, Superseded, byEvent},
	{Waiting, Cancel, Cancelled, always},
	{Running, WaitStarted, Waiting, always},
	{Waiting, StartsEnded, Running, always},
	{Waiting, TimeLimit, Failed, always},
	{Running, SessionEnded, Failed, always},
	{Running, TimeLimit, Failed, always},
	{Running, PartLost, Failed, always},
	{Starting, RunnerRevoked, Failed, always},
	{Running, RunnerRevoked, Failed, always},
	{Queued, NewerRev, Superseded, byEvent},
	{Starting, NewerRev, Superseded, byEvent},
	{Running, NewerRev, Superseded, byEvent},
	{Delivering, NewerRev, Superseded, byEvent},
	{Queued, Cancel, Cancelled, always},
	{Starting, Cancel, Cancelled, always},
	{Running, Cancel, Cancelled, always},
	{Delivering, Cancel, Cancelled, always},
}

// Handles tells whether any rule gives the flow this event, whatever the state.
func Handles(flow Flow, on Signal) bool {
	return slices.ContainsFunc(rules, func(r rule) bool { return r.on == on && r.when(flow) })
}

// Next gives the state a task in this flow moves to on an event. A refused event leaves the state as it was.
func Next(flow Flow, from State, on Signal) (State, error) {
	for _, r := range rules {
		if r.from == from && r.on == on && r.when(flow) {
			return r.to, nil
		}
	}
	return from, fmt.Errorf("%w: %s on %s in a %s task", ErrRefused, on, from, flow)
}
